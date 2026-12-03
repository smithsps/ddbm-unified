package app

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/smithsps/ddbm-unified/internal/domain"
	"github.com/smithsps/ddbm-unified/internal/riot"
)

func finishGamble(t *testing.T, s *Service, id string) {
	t.Helper()
	if err := s.ProjectMarket(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	if err := s.Store.CancelMarket(context.Background(), domain.CancelMarketRequest{GuildID: s.GuildID, MarketID: id, ActorID: "owner", RequestKey: "cancel:" + id, Now: s.now()}); err != nil {
		t.Fatal(err)
	}
}
func TestFinishedMarketFoldsIntoTodaysRollupAndItsBoardIsDeleted(t *testing.T) {
	s, f, _, _ := newService(t)
	id := gambleMarket(t, s, "")
	finishGamble(t, s, id)
	if err := s.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	entries, err := s.Store.RollupEntries(context.Background(), s.GuildID, "2026-09-02", 1)
	if err != nil || len(entries) != 1 || !strings.Contains(entries[0].Text, "refunded") {
		t.Fatal(entries, err)
	}
	p, _ := s.Store.GetMarketProjection(context.Background(), id)
	if p.Status != "folded" || len(f.deleted) != 1 || f.deleted[0].MessageID != p.MessageID {
		t.Fatal(p, f.deleted)
	}
	if err := s.ProjectMarket(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	if f.created != 2 {
		t.Fatal(f.created)
	}
}
func TestBoardIsNotDeletedUntilTheRollupIsPosted(t *testing.T) {
	s, f, _, c := newService(t)
	id := gambleMarket(t, s, "")
	finishGamble(t, s, id)
	f.failCreate = 1
	if err := s.Reconcile(context.Background()); err == nil {
		t.Fatal("expected Discord failure")
	}
	if len(f.deleted) != 0 {
		t.Fatal(f.deleted)
	}
	c.advance(2 * time.Minute)
	if err := s.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(f.deleted) != 1 {
		t.Fatal(f.deleted)
	}
}
func TestRollupForANewEconomyDayIsANewMessage(t *testing.T) {
	s, f, _, c := newService(t)
	id := gambleMarket(t, s, "")
	finishGamble(t, s, id)
	if err := s.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	c.advance(24 * time.Hour)
	m := domain.Market{ID: "second", GuildID: s.GuildID, Title: "Second", CreatedBy: "owner", WinLabel: "Yes", LoseLabel: "No"}
	if err := s.Store.CreateMarket(context.Background(), domain.CreateMarketRequest{Market: m, ActorID: "owner", RequestKey: "second", Now: s.now()}); err != nil {
		t.Fatal(err)
	}
	if err := s.registerBoard(context.Background(), m.ID, s.now()); err != nil {
		t.Fatal(err)
	}
	finishGamble(t, s, m.ID)
	if err := s.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	if f.created != 4 {
		t.Fatal(f.created)
	}
	entries, err := s.Store.RollupEntries(context.Background(), s.GuildID, "2026-09-03", 1)
	if err != nil || len(entries) != 1 {
		t.Fatal(entries, err)
	}
}
func TestRollupStartsANewPartWhenTheMessageWouldBeTooLong(t *testing.T) {
	s, _, _, _ := newService(t)
	id := gambleMarket(t, s, "")
	ctx := context.Background()
	for _, market := range []string{id, "second"} {
		if market == "second" {
			if err := s.Store.CreateMarket(ctx, domain.CreateMarketRequest{Market: domain.Market{ID: market, GuildID: s.GuildID, Title: "Second", CreatedBy: "owner", WinLabel: "Yes", LoseLabel: "No"}, ActorID: "owner", RequestKey: "second", Now: s.now()}); err != nil {
				t.Fatal(err)
			}
			if err := s.registerBoard(ctx, market, s.now()); err != nil {
				t.Fatal(err)
			}
		}
		part, err := s.Store.AppendRollupEntry(ctx, domain.RollupEntry{MarketID: market, GuildID: s.GuildID, Day: "2026-09-02", Text: strings.Repeat("x", 2000), CreatedAt: s.now()}, 3500, market, s.now())
		want := 1
		if market == "second" {
			want = 2
		}
		if err != nil || part != want {
			t.Fatal(part, err)
		}
	}
}
func TestFoldingTwiceAddsOneEntry(t *testing.T) {
	s, f, _, _ := newService(t)
	id := gambleMarket(t, s, "")
	finishGamble(t, s, id)
	for range 2 {
		if err := s.Reconcile(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	entries, err := s.Store.RollupEntries(context.Background(), s.GuildID, "2026-09-02", 1)
	if err != nil || len(entries) != 1 || f.created != 2 {
		t.Fatal(entries, f.created, err)
	}
	e := entries[0]
	part, err := s.Store.AppendRollupEntry(context.Background(), e, 3500, "unused", s.now())
	if err != nil || part != 1 {
		t.Fatal(part, err)
	}
}
func TestPingIsDeletedWhenItsMarketFolds(t *testing.T) {
	s, f, _, _ := newSocialService(t)
	id := gambleMarket(t, s, "")
	handle(t, s, command("alice", "bet", "alerts", nil))
	s.announceMarket(context.Background(), id, "new market")
	pings, err := s.Store.MarketPings(context.Background(), id)
	if err != nil || len(pings) != 1 {
		t.Fatal(pings, err)
	}
	finishGamble(t, s, id)
	if err := s.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(f.deleted) != 2 {
		t.Fatal(f.deleted)
	}
	pings, err = s.Store.MarketPings(context.Background(), id)
	if err != nil || len(pings) != 0 {
		t.Fatal(pings, err)
	}
}
func TestLeagueRollupEntryShowsBothTeams(t *testing.T) {
	p, api, _, store, c := newPoller(t)
	id := openLiveMarket(t, p, api, store, c)
	p.Service.Champions = fakeChampionData{names: map[int]string{1: "Annie", 2: "Olaf"}}
	if err := store.CancelMarket(context.Background(), domain.CancelMarketRequest{GuildID: testGuild, MarketID: id, ActorID: "system", RequestKey: "cancel", Now: c.Now()}); err != nil {
		t.Fatal(err)
	}
	e, err := p.Service.rollupEntry(context.Background(), id)
	if err != nil || !strings.Contains(e.Text, "\n-# ") || !strings.Contains(e.Text, "  vs  ") || strings.Contains(e.Text, "🟦") {
		t.Fatal(e, err)
	}
}

// settleLeagueGame ends Alice's live game as a win that ran the given length.
func settleLeagueGame(t *testing.T, p *RiotPoller, api *fakeRiot, c *fixedClock, started time.Time, length time.Duration) {
	t.Helper()
	endGame(t, p, api, c)
	api.setMatch(riot.Match{
		MatchID: liveMatchID, GameID: "4001", PlatformID: "NA1", QueueID: 420,
		DurationSeconds: int(length.Seconds()), StartedAt: started, EndedAt: started.Add(length),
		Participants: []riot.MatchParticipant{{PUUID: "puuid-alice", Win: true, TeamID: 100}},
	})
	c.advance(3 * time.Minute)
	if err := p.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
}
func TestSettlingAGameRecordsEachPlayersPosition(t *testing.T) {
	p, api, _, store, c := newPoller(t)
	started := c.Now()
	id := openLiveMarket(t, p, api, store, c)
	endGame(t, p, api, c)
	api.setMatch(riot.Match{
		MatchID: liveMatchID, GameID: "4001", PlatformID: "NA1", QueueID: 420, DurationSeconds: 1800, StartedAt: started,
		Participants: []riot.MatchParticipant{{PUUID: "puuid-alice", Win: true, TeamID: 100, Position: "MIDDLE"}},
	})
	c.advance(3 * time.Minute)
	if err := p.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	players, err := store.RiotMarketParticipants(context.Background(), id)
	if err != nil || len(players) != 1 || players[0].Position != "MIDDLE" {
		t.Fatal(players, err)
	}
}
func TestRollupEntryLeavesOutBetStatsWhenNobodyBet(t *testing.T) {
	p, api, _, store, c := newPoller(t)
	started := c.Now()
	id := openLiveMarket(t, p, api, store, c)
	settleLeagueGame(t, p, api, c, started, 31*time.Minute)
	e, err := p.Service.rollupEntry(context.Background(), id)
	if err != nil || !strings.HasPrefix(e.Text, "✅ **Alice** won ·") || strings.Contains(e.Text, "bet") || strings.Contains(e.Text, "paid") {
		t.Fatal(e, err)
	}
}
func TestRollupEntryShowsWhenTheGameStartedAndItsTrueLength(t *testing.T) {
	p, api, _, store, c := newPoller(t)
	started := c.Now()
	id := openLiveMarket(t, p, api, store, c)
	// The poller notices the game is over minutes late; the length must come from the match record.
	settleLeagueGame(t, p, api, c, started, 31*time.Minute)
	e, err := p.Service.rollupEntry(context.Background(), id)
	if want := fmt.Sprintf(" · <t:%d:t> · 31m", started.Unix()); err != nil || !strings.Contains(e.Text, want) {
		t.Fatal(e, err, want)
	}
}
func TestRollupEntryCountsASingleBetInTheSingular(t *testing.T) {
	p, api, _, store, c := newPoller(t)
	started := c.Now()
	id := openLiveMarket(t, p, api, store, c)
	bet(t, store, id, "backer", domain.SideWin, 100)
	settleLeagueGame(t, p, api, c, started, 31*time.Minute)
	e, err := p.Service.rollupEntry(context.Background(), id)
	if err != nil || !strings.Contains(e.Text, " · 1 bet · ") || !strings.Contains(e.Text, " · top ") {
		t.Fatal(e, err)
	}
}
