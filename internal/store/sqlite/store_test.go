package sqlite

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/smithsps/ddbm-unified/internal/domain"
)

const guild = "guild-1"

func newStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(context.Background(), filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func at(hour int) time.Time { return time.Date(2026, 9, 2, hour, 0, 0, 0, time.UTC) }

func balance(t *testing.T, s *Store, user string) int64 {
	t.Helper()
	b, err := s.Balance(context.Background(), guild, user)
	if err != nil {
		t.Fatalf("balance %s: %v", user, err)
	}
	return b
}

func fund(t *testing.T, s *Store, user string, amount int64) {
	t.Helper()
	if _, err := s.Credit(context.Background(), domain.CreditRequest{
		GuildID: guild, UserID: user, Amount: amount, Kind: domain.EntryAdjustment,
		Reference: "seed:" + user, RequestKey: "seed:" + user, Now: at(12),
	}); err != nil {
		t.Fatalf("fund %s: %v", user, err)
	}
}

func TestCreditIsIdempotentPerRequestKey(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	r := domain.CreditRequest{GuildID: guild, UserID: "u1", Amount: 100, Kind: domain.EntryAdjustment, Reference: "ref-1", RequestKey: "key-1", Now: at(12)}
	first, err := s.Credit(ctx, r)
	if err != nil {
		t.Fatalf("first credit: %v", err)
	}
	second, err := s.Credit(ctx, r)
	if err != nil {
		t.Fatalf("replayed credit: %v", err)
	}
	if first.ID != second.ID {
		t.Fatalf("replay created a second ledger row: %d then %d", first.ID, second.ID)
	}
	if got := balance(t, s, "u1"); got != 100 {
		t.Fatalf("balance after replay = %d, want 100", got)
	}
}

func TestCreditRejectsOverdraft(t *testing.T) {
	s := newStore(t)
	fund(t, s, "u1", 50)
	_, err := s.Credit(context.Background(), domain.CreditRequest{
		GuildID: guild, UserID: "u1", Amount: -51, Kind: domain.EntryBetEscrow,
		Reference: "ref-2", RequestKey: "key-2", Now: at(12),
	})
	if !errors.Is(err, domain.ErrInsufficientFunds) {
		t.Fatalf("overdraft error = %v, want domain.ErrInsufficientFunds", err)
	}
	if got := balance(t, s, "u1"); got != 50 {
		t.Fatalf("balance after refused debit = %d, want 50", got)
	}
}

func TestClaimGrantOncePerWindow(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	if _, ok, err := s.ClaimGrant(ctx, domain.GrantRequest{GuildID: guild, UserID: "u1", RequestKey: "welcome-1", Kind: domain.GrantWelcome, Now: at(12)}); err != nil || !ok {
		t.Fatalf("welcome grant: ok=%v err=%v", ok, err)
	}
	if _, ok, err := s.ClaimGrant(ctx, domain.GrantRequest{GuildID: guild, UserID: "u1", RequestKey: "welcome-2", Kind: domain.GrantWelcome, Now: at(13)}); err != nil || ok {
		t.Fatalf("second welcome grant: ok=%v err=%v", ok, err)
	}
	if _, ok, err := s.ClaimGrant(ctx, domain.GrantRequest{GuildID: guild, UserID: "u1", RequestKey: "daily-1", Kind: domain.GrantDaily, Now: at(12)}); err != nil || !ok {
		t.Fatalf("first daily: ok=%v err=%v", ok, err)
	}
	if _, ok, err := s.ClaimGrant(ctx, domain.GrantRequest{GuildID: guild, UserID: "u1", RequestKey: "daily-2", Kind: domain.GrantDaily, Now: at(20)}); err != nil || ok {
		t.Fatalf("same-window daily: ok=%v err=%v", ok, err)
	}
	next := at(12).Add(24 * time.Hour)
	if _, ok, err := s.ClaimGrant(ctx, domain.GrantRequest{GuildID: guild, UserID: "u1", RequestKey: "daily-3", Kind: domain.GrantDaily, Now: next}); err != nil || !ok {
		t.Fatalf("next-window daily: ok=%v err=%v", ok, err)
	}
	want := domain.Grant500Amount + 2*domain.Daily50Amount
	if got := balance(t, s, "u1"); got != want {
		t.Fatalf("balance = %d, want %d", got, want)
	}
}

func TestClaimVanityEnforcesLimitsAndReplay(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	claim := func(key string, when time.Time) error {
		return s.ClaimVanity(ctx, domain.VanityClaimRequest{
			GuildID: guild, GiverID: "giver", RecipientID: "taker",
			Type: domain.VanityLeader, RequestKey: key, Now: when,
		})
	}
	if err := claim("v1", at(12)); err != nil {
		t.Fatalf("first claim: %v", err)
	}
	if err := claim("v1", at(12)); err != nil {
		t.Fatalf("replayed claim must be a no-op: %v", err)
	}
	if err := claim("v2", at(13)); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("daily limit error = %v, want domain.ErrConflict", err)
	}
	daily, weekly, err := s.VanityTotals(ctx, guild, "giver", domain.VanityLeader, at(13))
	if err != nil || daily != 1 || weekly != 1 {
		t.Fatalf("totals daily=%d weekly=%d err=%v", daily, weekly, err)
	}
	// Leader allows three per week, so the next two days succeed and the fourth fails.
	if err := claim("v3", at(12).AddDate(0, 0, 1)); err != nil {
		t.Fatalf("day two: %v", err)
	}
	if err := claim("v4", at(12).AddDate(0, 0, 2)); err != nil {
		t.Fatalf("day three: %v", err)
	}
	if err := claim("v5", at(12).AddDate(0, 0, 3)); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("weekly limit error = %v, want domain.ErrConflict", err)
	}
}

func TestVanityGivenToCountsOnlyThatGiverAndRecipient(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	claim := func(giver, recipient, key string, when time.Time) error {
		return s.ClaimVanity(ctx, domain.VanityClaimRequest{
			GuildID: guild, GiverID: giver, RecipientID: recipient,
			Type: domain.VanityCarry, RequestKey: key, Now: when,
		})
	}
	if err := claim("giver", "taker", "v1", at(12)); err != nil {
		t.Fatalf("first claim: %v", err)
	}
	if err := claim("giver", "taker", "v2", at(12).AddDate(0, 0, 1)); err != nil {
		t.Fatalf("second claim: %v", err)
	}
	// A different giver, and a claim of a different kind, must not count.
	if err := claim("someone-else", "taker", "v3", at(12).AddDate(0, 0, 2)); err != nil {
		t.Fatalf("other giver's claim: %v", err)
	}
	n, err := s.VanityGivenTo(ctx, guild, "giver", "taker", domain.VanityCarry)
	if err != nil || n != 2 {
		t.Fatalf("given to = %d, err = %v, want 2", n, err)
	}
	if n, err := s.VanityGivenTo(ctx, guild, "giver", "taker", domain.VanityLeader); err != nil || n != 0 {
		t.Fatalf("given to (wrong kind) = %d, err = %v, want 0", n, err)
	}
}

func openMarket(t *testing.T, s *Store, id string) {
	t.Helper()
	err := s.CreateMarket(context.Background(), domain.CreateMarketRequest{
		Market: domain.Market{
			ID: id, GuildID: guild, Title: "Will it happen?", CreatedBy: "creator",
			WinLabel: "Yes", LoseLabel: "No",
		},
		ActorID: "creator", RequestKey: "create:" + id, Now: at(12),
	})
	if err != nil {
		t.Fatalf("create market: %v", err)
	}
}

func TestPlaceBetEscrowsTopsUpAndRefusesSideSwitch(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	openMarket(t, s, "m1")
	fund(t, s, "alice", 500)
	if _, err := s.PlaceBet(ctx, domain.PlaceBetRequest{GuildID: guild, MarketID: "m1", UserID: "alice", Side: domain.SideWin, Amount: 100, RequestKey: "bet-1", Now: at(12)}); err != nil {
		t.Fatalf("first bet: %v", err)
	}
	bet, err := s.PlaceBet(ctx, domain.PlaceBetRequest{GuildID: guild, MarketID: "m1", UserID: "alice", Side: domain.SideWin, Amount: 50, RequestKey: "bet-2", Now: at(13)})
	if err != nil {
		t.Fatalf("same-side top-up: %v", err)
	}
	if bet.Stake != 150 {
		t.Fatalf("stake after top-up = %d, want 150", bet.Stake)
	}
	if got := balance(t, s, "alice"); got != 350 {
		t.Fatalf("balance after escrow = %d, want 350", got)
	}
	replay, err := s.PlaceBet(ctx, domain.PlaceBetRequest{GuildID: guild, MarketID: "m1", UserID: "alice", Side: domain.SideWin, Amount: 50, RequestKey: "bet-2", Now: at(13)})
	if err != nil {
		t.Fatalf("replayed bet: %v", err)
	}
	if replay.Stake != 150 || balance(t, s, "alice") != 350 {
		t.Fatalf("replay changed state: stake=%d balance=%d", replay.Stake, balance(t, s, "alice"))
	}
	if _, err := s.PlaceBet(ctx, domain.PlaceBetRequest{GuildID: guild, MarketID: "m1", UserID: "alice", Side: domain.SideLose, Amount: 10, RequestKey: "bet-3", Now: at(13)}); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("side switch error = %v, want domain.ErrConflict", err)
	}
}

func TestPlaceBetRejectedAfterLock(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	openMarket(t, s, "m1")
	fund(t, s, "alice", 500)
	if err := s.LockMarket(ctx, domain.LockMarketRequest{GuildID: guild, MarketID: "m1", ActorID: "creator", RequestKey: "lock-1", Now: at(13)}); err != nil {
		t.Fatalf("lock: %v", err)
	}
	if _, err := s.PlaceBet(ctx, domain.PlaceBetRequest{GuildID: guild, MarketID: "m1", UserID: "alice", Side: domain.SideWin, Amount: 10, RequestKey: "bet-late", Now: at(14)}); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("bet after lock = %v, want domain.ErrConflict", err)
	}
}

func TestResolveRequiresSecondPartyConfirmationAndSettles(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	openMarket(t, s, "m1")
	fund(t, s, "alice", 500)
	fund(t, s, "bob", 500)
	mustBet := func(user, side string, amount int64, key string) {
		t.Helper()
		if _, err := s.PlaceBet(ctx, domain.PlaceBetRequest{GuildID: guild, MarketID: "m1", UserID: user, Side: side, Amount: amount, RequestKey: key, Now: at(12)}); err != nil {
			t.Fatalf("bet %s: %v", key, err)
		}
	}
	mustBet("alice", domain.SideWin, 100, "bet-a")
	mustBet("bob", domain.SideLose, 100, "bet-b")

	if err := s.ResolveMarket(ctx, domain.ResolveMarketRequest{GuildID: guild, MarketID: "m1", ActorID: "alice", WinningSide: domain.SideWin, RequestKey: "resolve-1", Now: at(14)}); err != nil {
		t.Fatalf("resolve: %v", err)
	}
	m, err := s.GetMarket(ctx, guild, "m1")
	if err != nil || m.State != domain.MarketPendingConfirmation || m.WinningSide != domain.SideWin {
		t.Fatalf("market after resolve: %+v err=%v", m, err)
	}
	if _, err := s.ConfirmMarket(ctx, domain.ConfirmMarketRequest{GuildID: guild, MarketID: "m1", ActorID: "alice", RequestKey: "confirm-self", Now: at(15)}); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("self-confirmation = %v, want domain.ErrConflict", err)
	}
	settlements, err := s.ConfirmMarket(ctx, domain.ConfirmMarketRequest{GuildID: guild, MarketID: "m1", ActorID: "carol", RequestKey: "confirm-1", Now: at(15)})
	if err != nil {
		t.Fatalf("confirm: %v", err)
	}
	if len(settlements) != 2 {
		t.Fatalf("settlements = %d, want 2", len(settlements))
	}
	// Alice staked 100 against a 100 losing pool: profit 100, payout 200.
	if got := balance(t, s, "alice"); got != 600 {
		t.Fatalf("winner balance = %d, want 600", got)
	}
	if got := balance(t, s, "bob"); got != 400 {
		t.Fatalf("loser balance = %d, want 400", got)
	}
	if got := balance(t, s, "_market_pool"); got != 0 {
		t.Fatalf("pool balance = %d, want 0", got)
	}
	replay, err := s.ConfirmMarket(ctx, domain.ConfirmMarketRequest{GuildID: guild, MarketID: "m1", ActorID: "carol", RequestKey: "confirm-1", Now: at(16)})
	if err != nil {
		t.Fatalf("replayed confirm: %v", err)
	}
	if len(replay) != 2 || balance(t, s, "alice") != 600 {
		t.Fatalf("replay changed state: %d settlements, alice=%d", len(replay), balance(t, s, "alice"))
	}
	if m, err = s.GetMarket(ctx, guild, "m1"); err != nil || m.State != domain.MarketResolved {
		t.Fatalf("market after confirm: %+v err=%v", m, err)
	}
}

func TestSettlementConservesCoins(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	openMarket(t, s, "m1")
	fund(t, s, "alice", 1000)
	fund(t, s, "bob", 1000)
	fund(t, s, "carol", 1000)
	bets := []struct {
		user, side, key string
		amount          int64
	}{
		{"alice", domain.SideWin, "b1", 300},
		{"bob", domain.SideWin, "b2", 100},
		{"carol", domain.SideLose, "b3", 200},
	}
	for _, b := range bets {
		if _, err := s.PlaceBet(ctx, domain.PlaceBetRequest{GuildID: guild, MarketID: "m1", UserID: b.user, Side: b.side, Amount: b.amount, RequestKey: b.key, Now: at(12)}); err != nil {
			t.Fatalf("bet %s: %v", b.key, err)
		}
	}
	if err := s.ResolveMarket(ctx, domain.ResolveMarketRequest{GuildID: guild, MarketID: "m1", ActorID: "carol", WinningSide: domain.SideWin, RequestKey: "resolve-1", Now: at(14)}); err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if _, err := s.ConfirmMarket(ctx, domain.ConfirmMarketRequest{GuildID: guild, MarketID: "m1", ActorID: "alice", RequestKey: "confirm-1", Now: at(15)}); err != nil {
		t.Fatalf("confirm: %v", err)
	}
	// Alice: stake 300, raw share 150, lifted to a 300 floor. Bob: stake 100,
	// raw share 50, lifted to 100. The 200 coins of lift are the only new money,
	// and the audit row must account for them rather than let them vanish.
	var minted, poolDelta, topup, poolDraw int64
	if err := s.DB().QueryRowContext(ctx, "SELECT minted,pool_delta,topup,pool_draw FROM settlement_aggregates WHERE market_id=?", "m1").Scan(&minted, &poolDelta, &topup, &poolDraw); err != nil {
		t.Fatalf("aggregate: %v", err)
	}
	if topup != 200 || poolDraw != 0 || minted != 200 {
		t.Fatalf("floor accounting: topup=%d pool_draw=%d minted=%d, want 200/0/200", topup, poolDraw, minted)
	}
	total := balance(t, s, "alice") + balance(t, s, "bob") + balance(t, s, "carol") + balance(t, s, "_market_pool")
	if total != 3000+minted {
		t.Fatalf("coins after settlement = %d, want %d (staked total plus the audited mint)", total, 3000+minted)
	}
}

// A funded market pool must absorb the floor guarantee instead of minting.
func TestSettlementDrawsFloorFromPoolBeforeMinting(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	openMarket(t, s, "m1")
	fund(t, s, "_market_pool", 500)
	fund(t, s, "alice", 1000)
	fund(t, s, "bob", 1000)
	fund(t, s, "carol", 1000)
	for _, b := range []struct {
		user, side, key string
		amount          int64
	}{
		{"alice", domain.SideWin, "b1", 300},
		{"bob", domain.SideWin, "b2", 100},
		{"carol", domain.SideLose, "b3", 200},
	} {
		if _, err := s.PlaceBet(ctx, domain.PlaceBetRequest{GuildID: guild, MarketID: "m1", UserID: b.user, Side: b.side, Amount: b.amount, RequestKey: b.key, Now: at(12)}); err != nil {
			t.Fatalf("bet %s: %v", b.key, err)
		}
	}
	if err := s.ResolveMarket(ctx, domain.ResolveMarketRequest{GuildID: guild, MarketID: "m1", ActorID: "carol", WinningSide: domain.SideWin, RequestKey: "resolve-1", Now: at(14)}); err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if _, err := s.ConfirmMarket(ctx, domain.ConfirmMarketRequest{GuildID: guild, MarketID: "m1", ActorID: "alice", RequestKey: "confirm-1", Now: at(15)}); err != nil {
		t.Fatalf("confirm: %v", err)
	}
	var minted, poolDraw int64
	if err := s.DB().QueryRowContext(ctx, "SELECT minted,pool_draw FROM settlement_aggregates WHERE market_id=?", "m1").Scan(&minted, &poolDraw); err != nil {
		t.Fatalf("aggregate: %v", err)
	}
	if minted != 0 || poolDraw != 200 {
		t.Fatalf("minted=%d pool_draw=%d, want 0/200", minted, poolDraw)
	}
	if got := balance(t, s, "_market_pool"); got != 300 {
		t.Fatalf("pool balance = %d, want 300", got)
	}
	total := balance(t, s, "alice") + balance(t, s, "bob") + balance(t, s, "carol") + balance(t, s, "_market_pool")
	if total != 3500 {
		t.Fatalf("coins after settlement = %d, want 3500 (nothing minted)", total)
	}
}

func TestCancelRefundsEveryStake(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	openMarket(t, s, "m1")
	fund(t, s, "alice", 500)
	fund(t, s, "bob", 500)
	if _, err := s.PlaceBet(ctx, domain.PlaceBetRequest{GuildID: guild, MarketID: "m1", UserID: "alice", Side: domain.SideWin, Amount: 120, RequestKey: "b1", Now: at(12)}); err != nil {
		t.Fatalf("bet: %v", err)
	}
	if _, err := s.PlaceBet(ctx, domain.PlaceBetRequest{GuildID: guild, MarketID: "m1", UserID: "bob", Side: domain.SideLose, Amount: 80, RequestKey: "b2", Now: at(12)}); err != nil {
		t.Fatalf("bet: %v", err)
	}
	if err := s.CancelMarket(ctx, domain.CancelMarketRequest{GuildID: guild, MarketID: "m1", ActorID: "creator", RequestKey: "cancel-1", Now: at(13)}); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	if got := balance(t, s, "alice"); got != 500 {
		t.Fatalf("alice = %d, want full refund of 500", got)
	}
	if got := balance(t, s, "bob"); got != 500 {
		t.Fatalf("bob = %d, want full refund of 500", got)
	}
	if err := s.CancelMarket(ctx, domain.CancelMarketRequest{GuildID: guild, MarketID: "m1", ActorID: "creator", RequestKey: "cancel-1", Now: at(14)}); err != nil {
		t.Fatalf("replayed cancel: %v", err)
	}
	if got := balance(t, s, "alice"); got != 500 {
		t.Fatalf("replayed cancel double-refunded: alice = %d", got)
	}
	m, err := s.GetMarket(ctx, guild, "m1")
	if err != nil || m.State != domain.MarketCanceled {
		t.Fatalf("market after cancel: %+v err=%v", m, err)
	}
}

func TestLockDueMarketsLocksOnlyExpiredOnes(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	for _, id := range []string{"due-1", "due-2", "later"} {
		locks := at(13)
		if id == "later" {
			locks = at(20)
		}
		err := s.CreateMarket(ctx, domain.CreateMarketRequest{
			Market: domain.Market{
				ID: id, GuildID: guild, Title: "t", CreatedBy: "creator",
				WinLabel: "Yes", LoseLabel: "No", LocksAt: locks,
			},
			ActorID: "creator", RequestKey: "create:" + id, Now: at(12),
		})
		if err != nil {
			t.Fatalf("create %s: %v", id, err)
		}
	}
	n, err := s.LockDueMarkets(ctx, guild, at(14))
	if err != nil {
		t.Fatalf("lock due: %v", err)
	}
	if n != 2 {
		t.Fatalf("locked %d markets, want 2", n)
	}
	if m, _ := s.GetMarket(ctx, guild, "later"); m.State != domain.MarketOpen {
		t.Fatalf("future market state = %s, want open", m.State)
	}
	if again, err := s.LockDueMarkets(ctx, guild, at(15)); err != nil || again != 0 {
		t.Fatalf("second sweep locked %d markets (err=%v), want 0", again, err)
	}
}

func TestConfiguredResetHourWindowsTheDailyClaim(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	if err := s.SetResetHour(11); err != nil {
		t.Fatalf("set reset hour: %v", err)
	}
	if err := s.SetResetHour(24); err == nil {
		t.Fatal("SetResetHour accepted an hour outside 0-23")
	}
	claim := func(key string, hour int) bool {
		t.Helper()
		_, ok, err := s.ClaimGrant(ctx, domain.GrantRequest{
			GuildID: guild, UserID: "u1", RequestKey: key, Kind: domain.GrantDaily, Now: at(hour),
		})
		if err != nil {
			t.Fatalf("claim %s: %v", key, err)
		}
		return ok
	}
	// 09:00 and 10:00 UTC are still the previous economy day at an 11:00 reset.
	if !claim("d1", 9) {
		t.Fatal("first claim was refused")
	}
	if claim("d2", 10) {
		t.Fatal("a second claim inside the same window paid out")
	}
	if !claim("d3", 11) {
		t.Fatal("the claim after the 11:00 turnover was refused")
	}
	if got := balance(t, s, "u1"); got != 2*domain.Daily50Amount {
		t.Fatalf("balance = %d, want two daily claims", got)
	}
}
