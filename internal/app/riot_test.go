package app

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/smithsps/ddbm-unified/internal/domain"
	"github.com/smithsps/ddbm-unified/internal/ports"
	"github.com/smithsps/ddbm-unified/internal/riot"
	"github.com/smithsps/ddbm-unified/internal/store/sqlite"
)

// fakeRiot serves canned Riot responses keyed by puuid and match ID.
type fakeRiot struct {
	mu       sync.Mutex
	games    map[string]riot.LiveGame
	gameErrs map[string]error
	matches  map[string]riot.Match
	matchErr error
	account  riot.Account
	calls    int
}

func newFakeRiot() *fakeRiot {
	return &fakeRiot{games: map[string]riot.LiveGame{}, gameErrs: map[string]error{}, matches: map[string]riot.Match{}}
}

func (f *fakeRiot) AccountByRiotID(context.Context, string, string, string) (riot.Account, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.account.PUUID == "" {
		return riot.Account{}, riot.ErrNotFound
	}
	return f.account, nil
}

func (f *fakeRiot) ActiveGame(_ context.Context, puuid, _ string) (riot.LiveGame, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if err, ok := f.gameErrs[puuid]; ok {
		return riot.LiveGame{}, err
	}
	if game, ok := f.games[puuid]; ok {
		return game, nil
	}
	return riot.LiveGame{}, riot.ErrNotFound
}

func (f *fakeRiot) Match(_ context.Context, matchID, _ string) (riot.Match, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.matchErr != nil {
		return riot.Match{}, f.matchErr
	}
	if match, ok := f.matches[matchID]; ok {
		return match, nil
	}
	return riot.Match{}, riot.ErrNotFound
}

func (f *fakeRiot) setGame(puuid string, game riot.LiveGame) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.games[puuid] = game
	delete(f.gameErrs, puuid)
}

func (f *fakeRiot) clearGame(puuid string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.games, puuid)
	delete(f.gameErrs, puuid)
}

func (f *fakeRiot) setGameErr(puuid string, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.gameErrs[puuid] = err
	delete(f.games, puuid)
}

func (f *fakeRiot) setMatch(match riot.Match) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.matches[match.MatchID] = match
}

const liveMatchID = "NA1_4001"

func liveGame(started time.Time, queue int, participants ...riot.LiveParticipant) riot.LiveGame {
	return riot.LiveGame{
		GameID: "4001", PlatformID: "NA1", MatchID: liveMatchID,
		QueueID: queue, StartedAt: started, Participants: participants,
	}
}

func newPoller(t *testing.T) (*RiotPoller, *fakeRiot, *fakeDiscord, *sqlite.Store, *fixedClock) {
	t.Helper()
	svc, fake, store, clock := newService(t)
	api := newFakeRiot()
	poller := NewRiotPoller(svc, api, nil, 0)
	return poller, api, fake, store, clock
}

func linkAccount(t *testing.T, store *sqlite.Store, clock *fixedClock, discordID, puuid, name string) {
	t.Helper()
	err := store.UpsertRiotAccount(context.Background(), domain.RiotAccount{
		GuildID: testGuild, DiscordUserID: discordID, DisplayName: name, PUUID: puuid,
		GameName: name, TagLine: "NA1", PlatformID: "NA1", RegionalRoute: "AMERICAS", AutoWatch: true,
	}, clock.Now())
	if err != nil {
		t.Fatalf("link %s: %v", name, err)
	}
}

func TestDiscoveryOpensOneMarketForALiveGame(t *testing.T) {
	poller, api, fake, store, clock := newPoller(t)
	ctx := context.Background()
	linkAccount(t, store, clock, "alice-discord", "puuid-alice", "Alice")
	linkAccount(t, store, clock, "bob-discord", "puuid-bob", "Bob")
	started := clock.Now().Add(-1 * time.Minute)
	game := liveGame(started, 420,
		riot.LiveParticipant{PUUID: "puuid-alice", TeamID: 100},
		riot.LiveParticipant{PUUID: "puuid-bob", TeamID: 100},
		riot.LiveParticipant{PUUID: "stranger", TeamID: 200})
	api.setGame("puuid-alice", game)
	api.setGame("puuid-bob", game)

	if err := poller.Tick(ctx); err != nil {
		t.Fatalf("tick: %v", err)
	}
	market, err := store.GetMarket(ctx, testGuild, "lol-"+liveMatchID)
	if err != nil {
		t.Fatalf("get market: %v", err)
	}
	if market.State != domain.MarketOpen {
		t.Fatalf("market state = %s, want open", market.State)
	}
	if !strings.Contains(market.Title, "Alice") || !strings.Contains(market.Title, "Bob") {
		t.Fatalf("title = %q, want both players named", market.Title)
	}
	if want := started.Add(5 * time.Minute); !market.LocksAt.Equal(want) {
		t.Fatalf("locks at %v, want %v", market.LocksAt, want)
	}
	if fake.created != 1 {
		t.Fatalf("posted %d boards, want 1", fake.created)
	}
	subjects, err := store.RiotMarketSubjects(ctx, market.ID)
	if err != nil || len(subjects) != 2 {
		t.Fatalf("subjects = %d (err=%v), want 2", len(subjects), err)
	}
	// A second pass must not open a duplicate market for the same game.
	clock.advance(2 * time.Minute)
	if err := poller.Tick(ctx); err != nil {
		t.Fatalf("second tick: %v", err)
	}
	if fake.created != 1 {
		t.Fatalf("a second pass posted another board (%d total)", fake.created)
	}
}

func TestDiscoverySkipsGamesItShouldNotBetOn(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name  string
		build func(*fakeRiot, *fixedClock)
	}{
		{"unbettable queue", func(api *fakeRiot, clock *fixedClock) {
			api.setGame("puuid-alice", liveGame(clock.Now(), 1700, riot.LiveParticipant{PUUID: "puuid-alice", TeamID: 100}))
		}},
		{"already past the betting window", func(api *fakeRiot, clock *fixedClock) {
			api.setGame("puuid-alice", liveGame(clock.Now().Add(-10*time.Minute), 420, riot.LiveParticipant{PUUID: "puuid-alice", TeamID: 100}))
		}},
		{"tracked members on opposing teams", func(api *fakeRiot, clock *fixedClock) {
			api.setGame("puuid-alice", liveGame(clock.Now(), 420,
				riot.LiveParticipant{PUUID: "puuid-alice", TeamID: 100},
				riot.LiveParticipant{PUUID: "puuid-bob", TeamID: 200}))
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			poller, api, fake, store, clock := newPoller(t)
			linkAccount(t, store, clock, "alice-discord", "puuid-alice", "Alice")
			linkAccount(t, store, clock, "bob-discord", "puuid-bob", "Bob")
			tc.build(api, clock)
			if err := poller.Tick(ctx); err != nil {
				t.Fatalf("tick: %v", err)
			}
			if _, err := store.GetMarket(ctx, testGuild, "lol-"+liveMatchID); !errors.Is(err, domain.ErrNotFound) {
				t.Fatalf("a market was opened anyway (err=%v)", err)
			}
			if fake.created != 0 {
				t.Fatalf("posted %d boards", fake.created)
			}
		})
	}
}

// openLiveMarket drives discovery so the rest of the machine has a real market.
func openLiveMarket(t *testing.T, poller *RiotPoller, api *fakeRiot, store *sqlite.Store, clock *fixedClock) string {
	t.Helper()
	ctx := context.Background()
	linkAccount(t, store, clock, "alice-discord", "puuid-alice", "Alice")
	api.setGame("puuid-alice", liveGame(clock.Now(), 420, riot.LiveParticipant{PUUID: "puuid-alice", TeamID: 100}))
	if err := poller.Tick(ctx); err != nil {
		t.Fatalf("discovery tick: %v", err)
	}
	marketID := "lol-" + liveMatchID
	if _, err := store.GetMarket(ctx, testGuild, marketID); err != nil {
		t.Fatalf("market was not opened: %v", err)
	}
	return marketID
}

func riotState(t *testing.T, store *sqlite.Store, marketID string) domain.RiotMarket {
	t.Helper()
	tracked, err := store.GetRiotMarket(context.Background(), marketID)
	if err != nil {
		t.Fatalf("get tracked market: %v", err)
	}
	return tracked
}

func TestTrackingNeedsTwoMissesBeforeCallingAGameOver(t *testing.T) {
	poller, api, _, store, clock := newPoller(t)
	ctx := context.Background()
	marketID := openLiveMarket(t, poller, api, store, clock)

	clock.advance(3 * time.Minute)
	if err := poller.Tick(ctx); err != nil {
		t.Fatalf("tick while live: %v", err)
	}
	if tracked := riotState(t, store, marketID); tracked.State != domain.RiotWatching || tracked.TrackingMisses != 0 {
		t.Fatalf("while live: state=%s misses=%d", tracked.State, tracked.TrackingMisses)
	}
	api.clearGame("puuid-alice")
	clock.advance(3 * time.Minute)
	if err := poller.Tick(ctx); err != nil {
		t.Fatalf("first miss: %v", err)
	}
	if tracked := riotState(t, store, marketID); tracked.State != domain.RiotWatching || tracked.TrackingMisses != 1 {
		t.Fatalf("after one miss: state=%s misses=%d", tracked.State, tracked.TrackingMisses)
	}
	clock.advance(3 * time.Minute)
	if err := poller.Tick(ctx); err != nil {
		t.Fatalf("second miss: %v", err)
	}
	if tracked := riotState(t, store, marketID); tracked.State != domain.RiotAwaiting {
		t.Fatalf("after two misses: state=%s, want awaiting_result", tracked.State)
	}
}

func TestSpectatorOutageIsNotEvidenceAGameEnded(t *testing.T) {
	poller, api, _, store, clock := newPoller(t)
	ctx := context.Background()
	marketID := openLiveMarket(t, poller, api, store, clock)
	api.setGameErr("puuid-alice", errors.New("riot: upstream returned 503"))
	for i := 0; i < 3; i++ {
		clock.advance(3 * time.Minute)
		if err := poller.Tick(ctx); err != nil {
			t.Fatalf("tick %d: %v", i, err)
		}
	}
	tracked := riotState(t, store, marketID)
	if tracked.State != domain.RiotWatching || tracked.TrackingMisses != 0 {
		t.Fatalf("an outage advanced the state machine: state=%s misses=%d", tracked.State, tracked.TrackingMisses)
	}
}

// bet funds a member and places a stake straight through the store.
func bet(t *testing.T, store *sqlite.Store, marketID, user, side string, amount int64) {
	t.Helper()
	ctx := context.Background()
	now := time.Date(2026, 9, 2, 12, 0, 0, 0, time.UTC)
	if _, err := store.Credit(ctx, domain.CreditRequest{
		GuildID: testGuild, UserID: user, Amount: 1000, Kind: domain.EntryAdjustment,
		Reference: "seed:" + user, RequestKey: "seed:" + user, Now: now,
	}); err != nil {
		t.Fatalf("fund %s: %v", user, err)
	}
	if _, err := store.PlaceBet(ctx, domain.PlaceBetRequest{
		GuildID: testGuild, MarketID: marketID, UserID: user, Side: side,
		Amount: amount, RequestKey: "bet:" + user, Now: now,
	}); err != nil {
		t.Fatalf("bet for %s: %v", user, err)
	}
}

func endGame(t *testing.T, poller *RiotPoller, api *fakeRiot, clock *fixedClock) {
	t.Helper()
	api.clearGame("puuid-alice")
	for i := 0; i < 2; i++ {
		clock.advance(3 * time.Minute)
		if err := poller.Tick(context.Background()); err != nil {
			t.Fatalf("tracking tick: %v", err)
		}
	}
}

func TestMatchResultSettlesTheMarketAutomatically(t *testing.T) {
	poller, api, _, store, clock := newPoller(t)
	ctx := context.Background()
	marketID := openLiveMarket(t, poller, api, store, clock)
	bet(t, store, marketID, "backer", domain.SideWin, 100)
	bet(t, store, marketID, "doubter", domain.SideLose, 100)
	endGame(t, poller, api, clock)

	api.setMatch(riot.Match{
		MatchID: liveMatchID, GameID: "4001", PlatformID: "NA1", QueueID: 420,
		DurationSeconds: 1800,
		Participants: []riot.MatchParticipant{
			{PUUID: "puuid-alice", Win: true, TeamID: 100},
			{PUUID: "stranger", Win: false, TeamID: 200},
		},
	})
	clock.advance(3 * time.Minute)
	if err := poller.Tick(ctx); err != nil {
		t.Fatalf("settlement tick: %v", err)
	}
	market, err := store.GetMarket(ctx, testGuild, marketID)
	if err != nil || market.State != domain.MarketResolved || market.WinningSide != domain.SideWin {
		t.Fatalf("market = %+v err=%v", market, err)
	}
	if tracked := riotState(t, store, marketID); tracked.State != domain.RiotSettled {
		t.Fatalf("tracking state = %s, want settled", tracked.State)
	}
	if got, _ := store.Balance(ctx, testGuild, "backer"); got != 1100 {
		t.Fatalf("winner balance = %d, want 1100", got)
	}
	if got, _ := store.Balance(ctx, testGuild, "doubter"); got != 900 {
		t.Fatalf("loser balance = %d, want 900", got)
	}
	// The audit must show a machine resolution confirmed by a distinct actor.
	var resolver, confirmer string
	if err = store.DB().QueryRowContext(ctx, "SELECT resolver_id,confirmer_id FROM settlement_aggregates WHERE market_id=?", marketID).Scan(&resolver, &confirmer); err != nil {
		t.Fatalf("aggregate: %v", err)
	}
	if resolver != "riot" || confirmer != "system" {
		t.Fatalf("audit actors = %s/%s, want riot/system", resolver, confirmer)
	}
}

func TestRemakeRefundsEveryStake(t *testing.T) {
	poller, api, _, store, clock := newPoller(t)
	ctx := context.Background()
	marketID := openLiveMarket(t, poller, api, store, clock)
	bet(t, store, marketID, "backer", domain.SideWin, 100)
	bet(t, store, marketID, "doubter", domain.SideLose, 250)
	endGame(t, poller, api, clock)

	api.setMatch(riot.Match{
		MatchID: liveMatchID, GameID: "4001", PlatformID: "NA1", DurationSeconds: 180,
		Participants: []riot.MatchParticipant{{PUUID: "puuid-alice", Win: false, TeamID: 100}},
	})
	clock.advance(3 * time.Minute)
	if err := poller.Tick(ctx); err != nil {
		t.Fatalf("settlement tick: %v", err)
	}
	market, _ := store.GetMarket(ctx, testGuild, marketID)
	if market.State != domain.MarketCanceled {
		t.Fatalf("market state = %s, want canceled", market.State)
	}
	for _, user := range []string{"backer", "doubter"} {
		if got, _ := store.Balance(ctx, testGuild, user); got != 1000 {
			t.Fatalf("%s balance = %d, want a full refund to 1000", user, got)
		}
	}
}

func TestAbandonedMarketShowsStatusOnItsBoardInsteadOfAnnouncing(t *testing.T) {
	poller, api, fake, store, clock := newPoller(t)
	ctx := context.Background()
	marketID := openLiveMarket(t, poller, api, store, clock)
	bet(t, store, marketID, "backer", domain.SideWin, 100)
	endGame(t, poller, api, clock)

	// Riot never returns the match.
	clock.advance(3 * time.Minute)
	if err := poller.Tick(ctx); err != nil {
		t.Fatalf("tick: %v", err)
	}
	if tracked := riotState(t, store, marketID); tracked.State != domain.RiotAwaiting {
		t.Fatalf("gave up too early: state=%s", tracked.State)
	}
	clock.advance(46 * time.Minute)
	if err := poller.Tick(ctx); err != nil {
		t.Fatalf("tick after the timeout: %v", err)
	}
	if tracked := riotState(t, store, marketID); tracked.State != domain.RiotAbandoned {
		t.Fatalf("state = %s, want abandoned", tracked.State)
	}
	market, _ := store.GetMarket(ctx, testGuild, marketID)
	if market.State == domain.MarketCanceled || market.State == domain.MarketResolved {
		t.Fatalf("an abandoned market must be left for a human, got %s", market.State)
	}
	if got, _ := store.Balance(ctx, testGuild, "backer"); got != 900 {
		t.Fatalf("stake was moved without a result: balance = %d", got)
	}
	if err := poller.Service.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if len(fake.notices) != 0 || !strings.Contains(fake.board.V2.Header, "Riot never reported a result.") {
		t.Fatalf("board=%+v notices=%v", fake.board, fake.notices)
	}
}

func TestAKeyRateLimitStopsThePassWithoutLosingWork(t *testing.T) {
	poller, api, _, store, clock := newPoller(t)
	ctx := context.Background()
	linkAccount(t, store, clock, "alice-discord", "puuid-alice", "Alice")
	api.setGameErr("puuid-alice", riot.RateLimitError{RetryAfter: 90 * time.Second, Type: "application"})
	if err := poller.Tick(ctx); err != nil {
		t.Fatalf("tick: %v", err)
	}
	due, err := store.DueRiotAccounts(ctx, testGuild, clock.Now(), 10)
	if err != nil {
		t.Fatalf("due accounts: %v", err)
	}
	if len(due) != 0 {
		t.Fatal("a rate-limited account is still due immediately")
	}
	clock.advance(91 * time.Second)
	if due, err = store.DueRiotAccounts(ctx, testGuild, clock.Now(), 10); err != nil || len(due) != 1 {
		t.Fatalf("after the retry window: %d due (err=%v)", len(due), err)
	}
}

func TestLinkingResolvesTheRiotIDBeforeStoringIt(t *testing.T) {
	svc, _, store, _ := newService(t)
	api := newFakeRiot()
	admin := AdminRiot{Service: svc, API: api}
	ctx := context.Background()

	if err := admin.LinkAccount(ctx, "u1", "NoTagHere", "NA1", "admin"); err == nil {
		t.Fatal("a Riot ID without a tag was accepted")
	}
	if err := admin.LinkAccount(ctx, "u1", "Name#TAG", "NOWHERE", "admin"); err == nil {
		t.Fatal("an unsupported platform was accepted")
	}
	// Riot does not know this ID, so it must not be stored.
	if err := admin.LinkAccount(ctx, "u1", "Ghost#TAG", "NA1", "admin"); err == nil {
		t.Fatal("an unknown Riot ID was accepted")
	}
	accounts, err := store.ListRiotAccounts(ctx, testGuild)
	if err != nil || len(accounts) != 0 {
		t.Fatalf("stored %d accounts after failures (err=%v)", len(accounts), err)
	}

	api.account = riot.Account{PUUID: "puuid-alice", GameName: "Alice", TagLine: "NA1"}
	if err := admin.LinkAccount(ctx, "u1", "Alice#NA1", "na1", "admin"); err != nil {
		t.Fatalf("link: %v", err)
	}
	accounts, err = store.ListRiotAccounts(ctx, testGuild)
	if err != nil || len(accounts) != 1 {
		t.Fatalf("accounts = %d (err=%v), want 1", len(accounts), err)
	}
	stored := accounts[0]
	if stored.PUUID != "puuid-alice" || stored.PlatformID != "NA1" || stored.RegionalRoute != "AMERICAS" || !stored.AutoWatch {
		t.Fatalf("stored account = %+v", stored)
	}
	listed, err := admin.ListAccounts(ctx)
	if err != nil || len(listed) != 1 || listed[0].RiotID != "Alice#NA1" {
		t.Fatalf("listed = %+v (err=%v)", listed, err)
	}
	if err := admin.SetAutoWatch(ctx, "puuid-alice", false, "admin"); err != nil {
		t.Fatalf("set watch: %v", err)
	}
	due, err := store.DueRiotAccounts(ctx, testGuild, svc.now(), 10)
	if err != nil || len(due) != 0 {
		t.Fatalf("an unwatched account is still polled: %d due (err=%v)", len(due), err)
	}
	if err := admin.UnlinkAccount(ctx, "puuid-alice", "admin"); err != nil {
		t.Fatalf("unlink: %v", err)
	}
	if accounts, err = store.ListRiotAccounts(ctx, testGuild); err != nil || len(accounts) != 0 {
		t.Fatalf("account survived unlinking: %d (err=%v)", len(accounts), err)
	}
}

func TestAdminCanLinkARiotAccountFromDiscord(t *testing.T) {
	svc, fake, store, clock := newService(t, "admin")
	api := newFakeRiot()
	api.account = riot.Account{PUUID: "puuid-new", GameName: "NewName", TagLine: "NA1"}
	svc.RiotAPI = api
	linkAccount(t, store, clock, "member", "puuid-old", "OldName")

	in := command("admin", "admin", "link", map[string]string{
		"user": "member", "riot_id": "NewName#NA1", "platform": "na1",
	})
	in.SubcommandGroup = "riot"
	handle(t, svc, in)
	confirmation := fake.lastMessage(t)
	if len(confirmation.Components) != 2 {
		t.Fatalf("confirmation = %+v", confirmation)
	}
	handle(t, svc, ports.Interaction{GuildID: testGuild, Kind: ports.InteractionComponent, User: ports.User{ID: "admin"}, CustomID: confirmation.Components[0].CustomID})
	accounts, err := store.ListRiotAccounts(context.Background(), testGuild)
	foundNew := false
	for _, account := range accounts {
		foundNew = foundNew || (account.PUUID == "puuid-new" && account.DiscordUserID == "member")
	}
	if err != nil || len(accounts) != 2 || !foundNew {
		t.Fatalf("accounts = %+v (err=%v), want added account", accounts, err)
	}
	if reply := fake.lastReply(t); !strings.Contains(reply, "Linked <@member>") {
		t.Fatalf("reply = %q", reply)
	}
}

func TestOnlyAdminsCanReplaceARiotLinkFromDiscord(t *testing.T) {
	svc, fake, store, _ := newService(t, "admin")
	api := newFakeRiot()
	api.account = riot.Account{PUUID: "puuid-new", GameName: "NewName", TagLine: "NA1"}
	svc.RiotAPI = api

	in := command("member", "admin", "link", map[string]string{
		"user": "member", "riot_id": "NewName#NA1", "platform": "NA1",
	})
	in.SubcommandGroup = "riot"
	handle(t, svc, in)
	accounts, err := store.ListRiotAccounts(context.Background(), testGuild)
	if err != nil || len(accounts) != 0 {
		t.Fatalf("accounts = %+v (err=%v), want no change", accounts, err)
	}
	if reply := fake.lastReply(t); !strings.Contains(reply, "Only configured admins") {
		t.Fatalf("reply = %q", reply)
	}
}

func TestARiotSideRateLimitShowsOnTheAccount(t *testing.T) {
	poller, api, _, store, clock := newPoller(t)
	ctx := context.Background()
	linkAccount(t, store, clock, "alice-discord", "puuid-alice", "Alice")
	api.setGameErr("puuid-alice", riot.RateLimitError{RetryAfter: 5 * time.Second, Type: "server"})
	if err := poller.Tick(ctx); err != nil {
		t.Fatalf("tick: %v", err)
	}
	accounts, err := store.ListRiotAccounts(ctx, testGuild)
	if err != nil || len(accounts) != 1 {
		t.Fatalf("accounts=%+v err=%v", accounts, err)
	}
	if accounts[0].SpectatorStatus != "rate limited" || accounts[0].LastError != "riot: rate limited (server); retry after 5s" {
		t.Fatalf("account = %+v", accounts[0])
	}
}

func TestARiotSideRateLimitMovesTheAccountToTheBackOfTheQueue(t *testing.T) {
	poller, api, _, store, clock := newPoller(t)
	ctx := context.Background()
	linkAccount(t, store, clock, "alice-discord", "puuid-alice", "Alice")
	linkAccount(t, store, clock, "bob-discord", "puuid-bob", "Bob")
	due, err := store.DueRiotAccounts(ctx, testGuild, clock.Now(), 10)
	if err != nil || len(due) != 2 {
		t.Fatalf("due=%+v err=%v", due, err)
	}
	first, second := due[0].PUUID, due[1].PUUID
	api.setGameErr(first, riot.RateLimitError{RetryAfter: 5 * time.Second, Type: "server"})
	if err := poller.Tick(ctx); err != nil {
		t.Fatalf("tick: %v", err)
	}
	if api.calls != 1 {
		t.Fatalf("polled %d accounts, want 1", api.calls)
	}
	clock.advance(poller.DiscoveryInterval)
	due, err = store.DueRiotAccounts(ctx, testGuild, clock.Now(), 10)
	if err != nil || len(due) != 2 || due[0].PUUID != second || due[1].PUUID != first {
		t.Fatalf("due=%+v err=%v, want %s before %s", due, err, second, first)
	}
}

func TestAGameThatHidesTheWatchedPlayerIsSkippedAndLogged(t *testing.T) {
	poller, api, fake, store, clock := newPoller(t)
	ctx := context.Background()
	var logs bytes.Buffer
	poller.Service.Logger = slog.New(slog.NewTextHandler(&logs, nil))
	linkAccount(t, store, clock, "alice-discord", "puuid-alice", "Alice")
	api.setGame("puuid-alice", liveGame(clock.Now(), 420,
		riot.LiveParticipant{TeamID: 100}, riot.LiveParticipant{TeamID: 200}))
	if err := poller.Tick(ctx); err != nil {
		t.Fatalf("tick: %v", err)
	}
	if _, err := store.GetMarket(ctx, testGuild, "lol-"+liveMatchID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("a market was opened anyway (err=%v)", err)
	}
	if fake.created != 0 {
		t.Fatalf("posted %d boards, want 0", fake.created)
	}
	if !strings.Contains(logs.String(), "League game "+liveMatchID+" for Alice does not list them (anonymous?); skipped") {
		t.Fatalf("missing anonymous-player log: %s", logs.String())
	}
}
