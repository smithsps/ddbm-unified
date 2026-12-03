package app

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/smithsps/ddbm-unified/internal/discord"
	"github.com/smithsps/ddbm-unified/internal/domain"
	"github.com/smithsps/ddbm-unified/internal/ports"
)

func gambleMarket(t *testing.T, s *Service, subject string) string {
	t.Helper()
	m := domain.Market{ID: "gamble", GuildID: s.GuildID, Title: "Will Alice win?", CreatedBy: "owner", SubjectID: subject, WinLabel: "Win", LoseLabel: "Loss"}
	if err := s.Store.CreateMarket(context.Background(), domain.CreateMarketRequest{Market: m, ActorID: "owner", RequestKey: "create:gamble", Now: s.now()}); err != nil {
		t.Fatal(err)
	}
	if err := s.registerBoard(context.Background(), m.ID, s.now()); err != nil {
		t.Fatal(err)
	}
	return m.ID
}

func TestSubjectCannotBetLossOnTheirOwnGame(t *testing.T) {
	s, _, _, _ := newService(t)
	id := gambleMarket(t, s, "alice")
	_, text, err := s.tryBet(context.Background(), "alice", id, "lose", 25, "loss")
	if err != nil || text != "You can't bet Loss on your own game." {
		t.Fatalf("%q %v", text, err)
	}
	b, text, err := s.tryBet(context.Background(), "alice", id, "win", 25, "win")
	if err != nil || text != "" || b.Stake != 25 {
		t.Fatalf("%+v %q %v", b, text, err)
	}
}
func TestBetOnTheOtherSideExplainsYouCannotSwitch(t *testing.T) {
	s, _, _, _ := newService(t)
	id := gambleMarket(t, s, "")
	s.tryBet(context.Background(), "alice", id, "win", 25, "first")
	_, text, err := s.tryBet(context.Background(), "alice", id, "lose", 25, "second")
	if err != nil || !strings.Contains(text, "already on **Win** with 25") || !strings.Contains(text, "can't switch sides") {
		t.Fatalf("%q %v", text, err)
	}
}
func TestBetAfterLockSaysWhenBettingClosed(t *testing.T) {
	s, _, _, _ := newService(t)
	id := gambleMarket(t, s, "")
	if err := s.Store.LockMarket(context.Background(), domain.LockMarketRequest{GuildID: s.GuildID, MarketID: id, ActorID: "owner", RequestKey: "lock", Now: s.now()}); err != nil {
		t.Fatal(err)
	}
	_, text, err := s.tryBet(context.Background(), "alice", id, "win", 25, "late")
	if err != nil || !strings.HasPrefix(text, "Betting on **Will Alice win?** closed <t:") {
		t.Fatalf("%q %v", text, err)
	}
	m := domain.Market{Title: "Timed", LocksAt: time.Unix(123, 0)}
	if closedBetText(m) != "Betting on **Timed** closed <t:123:R>." {
		t.Fatal(closedBetText(m))
	}
}
func TestBetOverTheBalanceShowsTheBalance(t *testing.T) {
	s, _, _, _ := newService(t)
	id := gambleMarket(t, s, "")
	s.ensureWelcome(context.Background(), "alice")
	balance, _ := s.Store.Balance(context.Background(), s.GuildID, "alice")
	_, text, err := s.tryBet(context.Background(), "alice", id, "win", balance+1, "too-much")
	if err != nil || !strings.Contains(text, "Pick a smaller amount, or use Max bet.") {
		t.Fatalf("%q %v", text, err)
	}
}

func TestAlertButtonTogglesTheRole(t *testing.T) {
	s, f, _, _ := newSocialService(t)
	id := gambleMarket(t, s, "")
	p, _ := s.Store.GetMarketProjection(context.Background(), id)
	in := command("alice", "", "", nil)
	in.Kind = ports.InteractionComponent
	in.CustomID = (discord.MarketIdentity{MarketID: id, Nonce: p.Nonce}).CustomID("alerts", "")
	handle(t, s, in)
	if !f.hasRole("alice", alertRole) {
		t.Fatal("role missing")
	}
	handle(t, s, in)
	if f.hasRole("alice", alertRole) {
		t.Fatal("role still applied")
	}
}
func TestLineupMarksEachTeam(t *testing.T) {
	s, _, _, _ := newService(t)
	s.Champions = fakeChampionData{names: map[int]string{1: "Annie", 2: "Olaf"}}
	got := s.teamLineup(context.Background(), 100, []domain.RiotParticipant{{ChampionID: 1, TeamID: 100}, {ChampionID: 2, TeamID: 200}})
	for _, marker := range []string{"⬛ ", "🟦 ", "🟥 "} {
		if !strings.Contains(got, marker) {
			t.Fatal(got)
		}
	}
}

func slipClick(t *testing.T, s *Service, action, value string) ports.Interaction {
	t.Helper()
	p, err := s.Store.GetMarketProjection(context.Background(), "gamble")
	if err != nil {
		t.Fatal(err)
	}
	in := command("alice", "", "", nil)
	in.Kind = ports.InteractionComponent
	in.CustomID = (discord.MarketIdentity{MarketID: "gamble", Nonce: p.Nonce}).CustomID(action, value)
	return in
}
func TestClickingASideOpensAPrivateBetSlip(t *testing.T) {
	s, f, _, _ := newService(t)
	gambleMarket(t, s, "")
	handle(t, s, slipClick(t, s, "side", "win"))
	if !strings.Contains(f.lastReply(t), "**Bet on Win**") || len(f.lastResponse.Components) != 5 {
		t.Fatal(f.lastResponse)
	}
}
func TestQuickBetPlacesTheAmountAndUpdatesTheSlip(t *testing.T) {
	s, f, _, _ := newService(t)
	gambleMarket(t, s, "")
	handle(t, s, slipClick(t, s, "quick", "win:25"))
	if !strings.Contains(f.lastReply(t), "✅ 25 on Win") || !strings.Contains(f.lastReply(t), "You have **25** on Win") {
		t.Fatal(f.lastResponse)
	}
}
func TestMaxBetBetsTheWholeBalanceBelowTheMatchCap(t *testing.T) {
	s, f, _, _ := newService(t)
	gambleMarket(t, s, "")
	handle(t, s, slipClick(t, s, "quick", "win:max"))
	balance, _ := s.Store.Balance(context.Background(), s.GuildID, "alice")
	if balance != 0 || !strings.Contains(f.lastReply(t), "Balance **0**") {
		t.Fatal(balance, f.lastResponse)
	}
}
func creditAlice(t *testing.T, s *Service, amount int64) {
	t.Helper()
	if err := s.ensureWelcome(context.Background(), "alice"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Store.Credit(context.Background(), domain.CreditRequest{GuildID: s.GuildID, UserID: "alice", Amount: amount, Kind: domain.EntryBetEscrow, Reference: "seed:alice", RequestKey: "seed:alice", Now: s.now()}); err != nil {
		t.Fatal(err)
	}
}
func TestMaxBetStopsAtTheMatchCap(t *testing.T) {
	s, f, _, _ := newService(t)
	gambleMarket(t, s, "")
	creditAlice(t, s, 1000)
	handle(t, s, slipClick(t, s, "quick", "win:max"))
	balance, _ := s.Store.Balance(context.Background(), s.GuildID, "alice")
	if balance != 500 || !strings.Contains(f.lastReply(t), "You have **1000** on Win") {
		t.Fatal(balance, f.lastReply(t))
	}
}
func TestMaxBetTopsAnExistingStakeUpToTheMatchCap(t *testing.T) {
	s, f, _, _ := newService(t)
	gambleMarket(t, s, "")
	creditAlice(t, s, 1000)
	handle(t, s, slipClick(t, s, "quick", "win:25"))
	handle(t, s, slipClick(t, s, "quick", "win:max"))
	if !strings.Contains(f.lastReply(t), "✅ 975 more on Win") || !strings.Contains(f.lastReply(t), "You have **1000** on Win") {
		t.Fatal(f.lastReply(t))
	}
}
func TestMaxBetAtTheMatchCapPlacesNothing(t *testing.T) {
	s, f, _, _ := newService(t)
	gambleMarket(t, s, "")
	creditAlice(t, s, 1000)
	handle(t, s, slipClick(t, s, "quick", "win:max"))
	handle(t, s, slipClick(t, s, "quick", "win:max"))
	balance, _ := s.Store.Balance(context.Background(), s.GuildID, "alice")
	if balance != 500 || !strings.Contains(f.lastReply(t), "You're already at the 1000 max.") {
		t.Fatal(balance, f.lastReply(t))
	}
}
func TestRetriedQuickBetDoesNotChargeTwice(t *testing.T) {
	s, _, _, _ := newService(t)
	gambleMarket(t, s, "")
	in := slipClick(t, s, "quick", "win:25")
	handle(t, s, in)
	first, _ := s.Store.Balance(context.Background(), s.GuildID, "alice")
	handle(t, s, in)
	second, _ := s.Store.Balance(context.Background(), s.GuildID, "alice")
	if first != second {
		t.Fatal(first, second)
	}
}
func TestSlipShowsTheEstimatedPayout(t *testing.T) {
	s, f, _, _ := newService(t)
	gambleMarket(t, s, "")
	ctx := context.Background()
	for _, user := range []string{"alice", "bob", "carol"} {
		if _, err := s.Store.Credit(ctx, domain.CreditRequest{GuildID: s.GuildID, UserID: user, Amount: 1000, Kind: domain.EntryBetEscrow, Reference: "seed:" + user, RequestKey: "seed:" + user, Now: s.now()}); err != nil {
			t.Fatal(err)
		}
	}
	for _, b := range []struct {
		user, side string
		amount     int64
	}{{"alice", "win", 100}, {"bob", "win", 100}, {"carol", "lose", 600}} {
		if _, text, err := s.tryBet(ctx, b.user, "gamble", b.side, b.amount, "bet:"+b.user); err != nil || text != "" {
			t.Fatal(text, err)
		}
	}
	handle(t, s, slipClick(t, s, "side", "win"))
	if !strings.Contains(f.lastReply(t), "**+300**") {
		t.Fatal(f.lastReply(t))
	}
}
func TestClaimingDailyFromTheSlipRefreshesTheBalance(t *testing.T) {
	s, f, _, _ := newService(t)
	gambleMarket(t, s, "")
	handle(t, s, slipClick(t, s, "quick", "win:max"))
	handle(t, s, slipClick(t, s, "daily", "win"))
	if !strings.Contains(f.lastReply(t), "🎁 +50 coins") || !strings.Contains(f.lastReply(t), "Balance **50**") {
		t.Fatal(f.lastReply(t))
	}
	handle(t, s, slipClick(t, s, "daily", "win"))
	if !strings.Contains(f.lastReply(t), "Already claimed today.") {
		t.Fatal(f.lastReply(t))
	}
}

func TestRetriedMaxBetUsesTheOriginalAmountAfterTheBalanceChanges(t *testing.T) {
	s, f, _, _ := newService(t)
	gambleMarket(t, s, "")
	in := slipClick(t, s, "quick", "win:max")
	handle(t, s, in)
	first, _ := s.Store.Balance(context.Background(), s.GuildID, "alice")
	handle(t, s, in)
	second, _ := s.Store.Balance(context.Background(), s.GuildID, "alice")
	if first != second || !strings.Contains(f.lastReply(t), "✅ ") || strings.Contains(f.lastReply(t), "positive") {
		t.Fatal(first, second, f.lastReply(t))
	}
}
