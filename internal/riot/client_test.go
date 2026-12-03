package riot

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func testClient(t *testing.T, handler http.HandlerFunc) *Client {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skipf("local HTTP listeners are unavailable: %v", err)
	}
	server := httptest.NewUnstartedServer(handler)
	server.Listener = listener
	server.Start()
	t.Cleanup(server.Close)
	client := New("test-key", 5*time.Second)
	client.BaseURL = server.URL
	client.MinInterval = 0
	return client
}

func TestActiveGameIsParsedIntoAMatchID(t *testing.T) {
	client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("X-Riot-Token"); got != "test-key" {
			t.Errorf("API key header = %q", got)
		}
		w.Write([]byte(`{"gameId":123456,"platformId":"na1","gameQueueConfigId":420,"gameStartTime":1788390000000,
			"participants":[{"puuid":"p1","teamId":100,"championId":7,"spell1Id":11,"spell2Id":4},{"puuid":"p2","teamId":200,"championId":8}]}`))
	})
	game, err := client.ActiveGame(context.Background(), "p1", "NA1")
	if err != nil {
		t.Fatalf("active game: %v", err)
	}
	if game.MatchID != "NA1_123456" {
		t.Fatalf("match ID = %q, want NA1_123456", game.MatchID)
	}
	if game.QueueID != 420 || len(game.Participants) != 2 || game.StartedAt.IsZero() {
		t.Fatalf("game = %+v", game)
	}
	if game.Participants[0].Spell1ID != 11 || game.Participants[0].Spell2ID != 4 {
		t.Fatalf("summoner spells = %+v", game.Participants[0])
	}
}

func TestActiveGameNotFoundIsASentinel(t *testing.T) {
	client := testClient(t, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNotFound) })
	if _, err := client.ActiveGame(context.Background(), "p1", "NA1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("error = %v, want ErrNotFound", err)
	}
}

func TestMatchResultAndRemakeDetection(t *testing.T) {
	calls := 0
	client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Write([]byte(`{"metadata":{"matchId":"NA1_123456"},"info":{"gameId":123456,"platformId":"NA1","queueId":420,
			"gameStartTimestamp":1788390000000,"gameDuration":1800,
			"participants":[{"puuid":"p1","win":true,"teamId":100},{"puuid":"p2","win":false,"teamId":200}]}}`))
	})
	match, err := client.Match(context.Background(), "NA1_123456", "AMERICAS")
	if err != nil {
		t.Fatalf("match: %v", err)
	}
	if won, found := match.Result("p1"); !won || !found {
		t.Fatalf("p1 result: won=%v found=%v", won, found)
	}
	if won, found := match.Result("p2"); won || !found {
		t.Fatalf("p2 result: won=%v found=%v", won, found)
	}
	if _, found := match.Result("nobody"); found {
		t.Fatal("an unrelated puuid was reported as a participant")
	}
	if match.Remake(5 * time.Minute) {
		t.Fatal("a 30-minute game was called a remake")
	}
	if match.EndedAt.IsZero() {
		t.Fatal("end time was not derived from the duration")
	}
	// A finished match never changes, so the second read is served from cache.
	if _, err = client.Match(context.Background(), "NA1_123456", "AMERICAS"); err != nil {
		t.Fatalf("cached match: %v", err)
	}
	if calls != 1 {
		t.Fatalf("hit Riot %d times for one finished match", calls)
	}
}

func TestMatchRecordsEachPlayersChampionAndPosition(t *testing.T) {
	client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"metadata":{"matchId":"NA1_1"},"info":{"gameId":1,"platformId":"NA1","queueId":420,"gameDuration":1800,
			"participants":[{"puuid":"p1","win":true,"teamId":100,"championId":222,"teamPosition":"BOTTOM"}]}}`))
	})
	match, err := client.Match(context.Background(), "NA1_1", "AMERICAS")
	if err != nil {
		t.Fatalf("match: %v", err)
	}
	if got := match.Participants[0]; got.ChampionID != 222 || got.Position != "BOTTOM" {
		t.Fatalf("participant = %+v", got)
	}
}

func TestShortGameIsARemake(t *testing.T) {
	match := Match{DurationSeconds: 120, Participants: []MatchParticipant{{PUUID: "p1", Win: false}}}
	if !match.Remake(5 * time.Minute) {
		t.Fatal("a two-minute game should be a remake")
	}
	if !(Match{}).Remake(5 * time.Minute) {
		t.Fatal("a match with no duration should be treated as a remake")
	}
}

func TestRateLimitBlocksFurtherCallsUntilRetryAfter(t *testing.T) {
	testKeyRateLimitBlocksFurtherCalls(t, "application")
}

func TestAMethodRateLimitAlsoBlocksEveryCall(t *testing.T) {
	testKeyRateLimitBlocksFurtherCalls(t, "method")
}

func testKeyRateLimitBlocksFurtherCalls(t *testing.T, limitType string) {
	t.Helper()
	calls := 0
	client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Header().Set("Retry-After", "30")
		w.Header().Set("X-Rate-Limit-Type", limitType)
		w.WriteHeader(http.StatusTooManyRequests)
	})
	now := time.Date(2026, 9, 2, 12, 0, 0, 0, time.UTC)
	client.Clock = func() time.Time { return now }
	var limit RateLimitError
	_, err := client.ActiveGame(context.Background(), "p1", "NA1")
	if !errors.As(err, &limit) || limit.RetryAfter != 30*time.Second || limit.Type != limitType || !limit.KeyLimit() {
		t.Fatalf("first error = %v", err)
	}
	if !errors.Is(err, ErrRateLimited) {
		t.Fatalf("a rate limit must classify as ErrRateLimited: %v", err)
	}
	if _, err = client.ActiveGame(context.Background(), "p1", "NA1"); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("second error = %v, want a local refusal", err)
	}
	if calls != 1 {
		t.Fatalf("made %d requests while rate limited, want 1", calls)
	}
	now = now.Add(31 * time.Second)
	if _, err = client.ActiveGame(context.Background(), "p1", "NA1"); !errors.Is(err, ErrRateLimited) || calls != 2 {
		t.Fatalf("after the retry window: err=%v calls=%d", err, calls)
	}
}

func TestUnconfiguredClientRefuses(t *testing.T) {
	client := New("", time.Second)
	if _, err := client.ActiveGame(context.Background(), "p1", "NA1"); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("error = %v, want ErrNotConfigured", err)
	}
}

func TestRegionalRoute(t *testing.T) {
	if got := RegionalRoute("na1"); got != "AMERICAS" {
		t.Fatalf("NA1 route = %q", got)
	}
	if got := RegionalRoute("nowhere"); got != "" {
		t.Fatalf("unknown platform route = %q, want empty", got)
	}
}

// Advancing the injected clock lets retries exercise the real block without
// spending wall-clock time waiting for Riot's window.
func recordRateLimitWaits(client *Client) (*time.Time, *[]time.Duration) {
	now := time.Date(2026, 9, 2, 12, 0, 0, 0, time.UTC)
	waits := []time.Duration{}
	client.Clock = func() time.Time { return now }
	client.sleep = func(ctx context.Context, d time.Duration) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		waits = append(waits, d)
		now = now.Add(d)
		return nil
	}
	return &now, &waits
}

func TestAServiceRateLimitIsRetriedAfterRetryAfter(t *testing.T) {
	calls := 0
	client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		if calls == 1 {
			w.Header().Set("Retry-After", "5")
			w.Header().Set("X-Rate-Limit-Type", "SERVER")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		w.Write([]byte(`{"gameId":123456,"platformId":"NA1","gameQueueConfigId":420}`))
	})
	_, waits := recordRateLimitWaits(client)
	game, err := client.ActiveGame(context.Background(), "p1", "NA1")
	if err != nil || game.MatchID != "NA1_123456" || calls != 2 {
		t.Fatalf("game=%+v err=%v calls=%d", game, err, calls)
	}
	if len(*waits) != 1 || (*waits)[0] != 5*time.Second {
		t.Fatalf("waits = %v, want [5s]", *waits)
	}
}

func TestAnUnlabelledRateLimitIsTreatedAsRiotSide(t *testing.T) {
	calls := 0
	client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		if calls == 1 {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	})
	_, waits := recordRateLimitWaits(client)
	_, err := client.ActiveGame(context.Background(), "p1", "NA1")
	if !errors.Is(err, ErrNotFound) || calls != 2 {
		t.Fatalf("error=%v calls=%d, want ErrNotFound and 2", err, calls)
	}
	if len(*waits) != 1 || (*waits)[0] != time.Second {
		t.Fatalf("waits = %v, want [1s]", *waits)
	}
}

func exhaustedServiceRateLimit(t *testing.T) (*Client, *time.Time, *int) {
	t.Helper()
	calls := 0
	client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Header().Set("Retry-After", "5")
		w.Header().Set("X-Rate-Limit-Type", "server")
		w.WriteHeader(http.StatusTooManyRequests)
	})
	now, waits := recordRateLimitWaits(client)
	_, err := client.ActiveGame(context.Background(), "p1", "NA1")
	var limited RateLimitError
	if !errors.Is(err, ErrRateLimited) || !errors.As(err, &limited) || limited.KeyLimit() || limited.Type != "server" || limited.RetryAfter != 5*time.Second {
		t.Fatalf("error = %v, want Riot-side rate limit", err)
	}
	if calls != 3 || len(*waits) != 2 || (*waits)[0] != 5*time.Second || (*waits)[1] != 5*time.Second {
		t.Fatalf("calls=%d waits=%v, want 3 calls and [5s 5s]", calls, *waits)
	}
	return client, now, &calls
}

func TestAServiceRateLimitGivesUpAfterTwoRetries(t *testing.T) {
	exhaustedServiceRateLimit(t)
}

func TestAServiceRateLimitStillBlocksOtherCallsForRetryAfter(t *testing.T) {
	client, now, calls := exhaustedServiceRateLimit(t)
	*now = now.Add(4 * time.Second)
	_, err := client.ActiveGame(context.Background(), "p2", "NA1")
	if !errors.Is(err, ErrRateLimited) || *calls != 3 {
		t.Fatalf("error=%v calls=%d, want local refusal after 3 requests", err, *calls)
	}
}
