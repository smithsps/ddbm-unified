package app

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/smithsps/ddbm-unified/internal/discord"
	"github.com/smithsps/ddbm-unified/internal/domain"
	"github.com/smithsps/ddbm-unified/internal/ports"
	"github.com/smithsps/ddbm-unified/internal/riot"
)

func nextClick(t *testing.T, s *Service, id, subject string) ports.Interaction {
	t.Helper()
	p, err := s.Store.GetMarketProjection(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	in := command("backer", "", "", nil)
	in.Kind = ports.InteractionComponent
	in.CustomID = (discord.MarketIdentity{MarketID: id, Nonce: p.Nonce}).CustomID("next", subject)
	return in
}
func openWaiting(t *testing.T, p *RiotPoller, source string) string {
	t.Helper()
	in := nextClick(t, p.Service, source, "alice-discord")
	handle(t, p.Service, in)
	return "next-" + in.ID
}
func nextGame(started time.Time, queue int) riot.LiveGame {
	game := liveGame(started, queue, riot.LiveParticipant{PUUID: "puuid-alice", TeamID: 100})
	game.GameID = "4002"
	game.MatchID = "NA1_4002"
	return game
}
func TestNextGameButtonOpensOneWaitingMarketPerPlayer(t *testing.T) {
	p, api, f, store, c := newPoller(t)
	source := openLiveMarket(t, p, api, store, c)
	id := openWaiting(t, p, source)
	first, _ := store.GetMarketProjection(context.Background(), id)
	if !strings.Contains(f.lastReply(t), "Opened **Alice's next game**") {
		t.Fatal(f.lastReply(t))
	}
	handle(t, p.Service, nextClick(t, p.Service, source, "alice-discord"))
	if !strings.Contains(f.lastReply(t), "/"+first.MessageID) {
		t.Fatal(f.lastReply(t))
	}
	waiting, err := store.WaitingNextGameMarkets(context.Background(), testGuild, []string{"alice-discord"})
	if err != nil || len(waiting) != 1 || waiting[0].MarketID != id {
		t.Fatal(waiting, err)
	}
}
func TestNextGameButtonForAPlayerNotInTheGameIsRejected(t *testing.T) {
	p, api, f, store, c := newPoller(t)
	source := openLiveMarket(t, p, api, store, c)
	handle(t, p.Service, nextClick(t, p.Service, source, "outsider"))
	if !strings.Contains(f.lastReply(t), "not a subject") {
		t.Fatal(f.lastReply(t))
	}
	waiting, err := store.WaitingNextGameMarkets(context.Background(), testGuild, []string{"outsider"})
	if err != nil || len(waiting) != 0 {
		t.Fatal(waiting, err)
	}
}
func TestWaitingMarketBindsToThePlayersNextGameInsteadOfOpeningANewOne(t *testing.T) {
	p, api, f, store, c := newPoller(t)
	source := openLiveMarket(t, p, api, store, c)
	id := openWaiting(t, p, source)
	bet(t, store, id, "backer", "win", 100)
	before, _ := store.GetMarketProjection(context.Background(), id)
	game := nextGame(c.Now(), 420)
	accounts, _ := store.ListRiotAccounts(context.Background(), testGuild)
	index := map[string]domain.RiotAccount{}
	for _, a := range accounts {
		index[a.PUUID] = a
	}
	if err := p.maybeOpenMarket(context.Background(), game, index); err != nil {
		t.Fatal(err)
	}
	m, err := store.GetMarket(context.Background(), testGuild, id)
	if err != nil || m.Title != "Will Alice win?" || !m.LocksAt.Equal(game.StartedAt.Add(p.BettingWindow)) {
		t.Fatal(m, err)
	}
	next, err := store.GetNextGameMarket(context.Background(), id)
	if err != nil || next.State != domain.NextGameBound {
		t.Fatal(next, err)
	}
	bettors, _ := store.MarketBettors(context.Background(), id)
	after, _ := store.GetMarketProjection(context.Background(), id)
	if len(bettors) != 1 || bettors[0].Stake != 100 || before.MessageID != after.MessageID {
		t.Fatal(bettors, before, after)
	}
	if _, err := store.GetMarket(context.Background(), testGuild, "lol-"+game.MatchID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatal(err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.created != 2 {
		t.Fatal(f.created)
	}
}
func TestWaitingMarketKeepsWaitingThroughANonBettingQueue(t *testing.T) {
	p, api, _, store, c := newPoller(t)
	source := openLiveMarket(t, p, api, store, c)
	id := openWaiting(t, p, source)
	accounts, _ := store.ListRiotAccounts(context.Background(), testGuild)
	index := map[string]domain.RiotAccount{}
	for _, a := range accounts {
		index[a.PUUID] = a
	}
	if err := p.maybeOpenMarket(context.Background(), nextGame(c.Now(), 450), index); err != nil {
		t.Fatal(err)
	}
	n, err := store.GetNextGameMarket(context.Background(), id)
	if err != nil || n.State != domain.NextGameWaiting {
		t.Fatal(n, err)
	}
}
func TestWaitingMarketIsRefundedAfterTwelveHoursWithoutAGame(t *testing.T) {
	p, api, _, store, c := newPoller(t)
	source := openLiveMarket(t, p, api, store, c)
	id := openWaiting(t, p, source)
	bet(t, store, id, "backer", "win", 100)
	c.advance(12 * time.Hour)
	if err := p.Service.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	m, err := store.GetMarket(context.Background(), testGuild, id)
	if err != nil || m.State != domain.MarketCanceled {
		t.Fatal(m, err)
	}
	n, err := store.GetNextGameMarket(context.Background(), id)
	if err != nil || n.State != domain.NextGameExpired {
		t.Fatal(n, err)
	}
	balance, _ := store.Balance(context.Background(), testGuild, "backer")
	if balance != 1000 {
		t.Fatal(balance)
	}
	e, err := p.Service.rollupEntry(context.Background(), id)
	if err != nil || e.Staked != 100 || !strings.Contains(e.Text, "no game within 12 hours · 1 bets refunded") {
		t.Fatal(e, err)
	}
	if err := p.Service.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	balance, _ = store.Balance(context.Background(), testGuild, "backer")
	if balance != 1000 {
		t.Fatal(balance)
	}
}
func TestBoundNextGameMarketCountsTowardBettingRecords(t *testing.T) {
	p, api, _, store, c := newPoller(t)
	source := openLiveMarket(t, p, api, store, c)
	id := openWaiting(t, p, source)
	bet(t, store, id, "backer", "win", 100)
	game := nextGame(c.Now(), 420)
	api.setGame("puuid-alice", game)
	c.advance(3 * time.Minute)
	if err := p.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	endGame(t, p, api, c)
	api.setMatch(riot.Match{MatchID: game.MatchID, GameID: game.GameID, PlatformID: "NA1", QueueID: 420, DurationSeconds: 1800, Participants: []riot.MatchParticipant{{PUUID: "puuid-alice", Win: true, TeamID: 100}}})
	c.advance(3 * time.Minute)
	if err := p.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	picks, err := store.RecordPicks(context.Background(), testGuild)
	if err != nil || len(picks) != 1 {
		t.Fatal(picks, err)
	}
	m, err := store.GetMarket(context.Background(), testGuild, id)
	if err != nil || m.State != domain.MarketResolved {
		t.Fatal(m, err)
	}
	e, err := p.Service.rollupEntry(context.Background(), id)
	if err != nil || !strings.Contains(e.Text, "next-game bet") {
		t.Fatal(e, err)
	}
}
func TestSharedGameBindsTheOldestWaitingMarketAndRefundsTheOthers(t *testing.T) {
	p, api, _, store, c := newPoller(t)
	source := openLiveMarket(t, p, api, store, c)
	first := openWaiting(t, p, source)
	c.advance(time.Second)
	linkAccount(t, store, c, "bob-discord", "puuid-bob", "Bob")
	// A separate live board proves Bob is a valid subject before clicking.
	bob := nextGame(c.Now(), 420)
	bob.GameID = "bob"
	bob.MatchID = "NA1_bob"
	bob.Participants = []riot.LiveParticipant{{PUUID: "puuid-bob", TeamID: 100}}
	index := map[string]domain.RiotAccount{"puuid-bob": {DiscordUserID: "bob-discord", PUUID: "puuid-bob", DisplayName: "Bob", PlatformID: "NA1"}}
	if err := p.maybeOpenMarket(context.Background(), bob, index); err != nil {
		t.Fatal(err)
	}
	in := nextClick(t, p.Service, "lol-NA1_bob", "bob-discord")
	handle(t, p.Service, in)
	second := "next-" + in.ID
	bet(t, store, second, "bob-backer", "win", 100)
	game := nextGame(c.Now(), 420)
	game.Participants = append(game.Participants, riot.LiveParticipant{PUUID: "puuid-bob", TeamID: 100})
	index["puuid-alice"] = domain.RiotAccount{DiscordUserID: "alice-discord", PUUID: "puuid-alice", DisplayName: "Alice", PlatformID: "NA1"}
	if err := p.maybeOpenMarket(context.Background(), game, index); err != nil {
		t.Fatal(err)
	}
	a, _ := store.GetNextGameMarket(context.Background(), first)
	b, _ := store.GetNextGameMarket(context.Background(), second)
	if a.State != domain.NextGameBound || b.State != domain.NextGameCanceled {
		t.Fatal(a, b)
	}
	balance, _ := store.Balance(context.Background(), testGuild, "bob-backer")
	if balance != 1000 {
		t.Fatal(balance)
	}
}
