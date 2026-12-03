package riot

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// API is the surface the application uses. Keeping it an interface lets the
// poller be tested without touching the network.
type API interface {
	AccountByRiotID(ctx context.Context, gameName, tagLine, route string) (Account, error)
	ActiveGame(ctx context.Context, puuid, platform string) (LiveGame, error)
	Match(ctx context.Context, matchID, route string) (Match, error)
}

// Client talks to Riot directly. It is safe for concurrent use.
type Client struct {
	APIKey     string
	HTTPClient *http.Client
	// MinInterval spaces requests out. Riot development keys allow 20 requests
	// per second; the default here is far below that because this process polls
	// a handful of accounts, not a leaderboard.
	MinInterval time.Duration
	// MatchTTL caches finished matches, which never change.
	MatchTTL time.Duration
	Clock    func() time.Time
	// BaseURL replaces Riot's per-region hosts. It exists so the client can be
	// pointed at a test server; leave it empty in production.
	BaseURL string

	sleep     func(ctx context.Context, d time.Duration) error
	mu        sync.Mutex
	nextAt    time.Time
	blockedTo time.Time
	cache     map[string]cachedMatch
}

type cachedMatch struct {
	match     Match
	missing   bool
	expiresAt time.Time
}

func New(apiKey string, timeout time.Duration) *Client {
	return &Client{
		APIKey:      apiKey,
		HTTPClient:  &http.Client{Timeout: timeout},
		MinInterval: 100 * time.Millisecond,
		MatchTTL:    6 * time.Hour,
	}
}

func (c *Client) Configured() bool { return c != nil && c.APIKey != "" }

func (c *Client) now() time.Time {
	if c.Clock != nil {
		return c.Clock()
	}
	return time.Now()
}

func (c *Client) AccountByRiotID(ctx context.Context, gameName, tagLine, route string) (Account, error) {
	path := "/riot/account/v1/accounts/by-riot-id/" + url.PathEscape(strings.TrimSpace(gameName)) + "/" + url.PathEscape(strings.TrimSpace(tagLine))
	var body struct {
		PUUID    string `json:"puuid"`
		GameName string `json:"gameName"`
		TagLine  string `json:"tagLine"`
	}
	if err := c.get(ctx, regionalHost(route), path, nil, &body); err != nil {
		return Account{}, err
	}
	if body.PUUID == "" {
		return Account{}, fmt.Errorf("riot: account response had no puuid")
	}
	return Account{PUUID: body.PUUID, GameName: body.GameName, TagLine: body.TagLine}, nil
}

func (c *Client) ActiveGame(ctx context.Context, puuid, platform string) (LiveGame, error) {
	if puuid == "" || platform == "" {
		return LiveGame{}, fmt.Errorf("riot: active game needs a puuid and platform")
	}
	var body struct {
		GameID       int64  `json:"gameId"`
		PlatformID   string `json:"platformId"`
		QueueID      int    `json:"gameQueueConfigId"`
		StartTime    int64  `json:"gameStartTime"`
		Participants []struct {
			PUUID      string `json:"puuid"`
			TeamID     int    `json:"teamId"`
			ChampionID int    `json:"championId"`
			Spell1ID   int    `json:"spell1Id"`
			Spell2ID   int    `json:"spell2Id"`
		} `json:"participants"`
	}
	if err := c.get(ctx, platformHost(platform), "/lol/spectator/v5/active-games/by-summoner/"+url.PathEscape(puuid), nil, &body); err != nil {
		return LiveGame{}, err
	}
	game := LiveGame{
		GameID:     strconv.FormatInt(body.GameID, 10),
		PlatformID: strings.ToUpper(body.PlatformID),
		QueueID:    body.QueueID,
		StartedAt:  millis(body.StartTime),
	}
	game.MatchID = game.PlatformID + "_" + game.GameID
	for _, p := range body.Participants {
		game.Participants = append(game.Participants, LiveParticipant{PUUID: p.PUUID, TeamID: p.TeamID, ChampionID: p.ChampionID, Spell1ID: p.Spell1ID, Spell2ID: p.Spell2ID})
	}
	return game, nil
}

func (c *Client) Match(ctx context.Context, matchID, route string) (Match, error) {
	if cached, ok := c.cachedMatch(matchID); ok {
		if cached.missing {
			return Match{}, ErrNotFound
		}
		return cached.match, nil
	}
	var body struct {
		Metadata struct {
			MatchID string `json:"matchId"`
		} `json:"metadata"`
		Info struct {
			GameID       int64  `json:"gameId"`
			PlatformID   string `json:"platformId"`
			QueueID      int    `json:"queueId"`
			StartStamp   int64  `json:"gameStartTimestamp"`
			Creation     int64  `json:"gameCreation"`
			EndStamp     int64  `json:"gameEndTimestamp"`
			Duration     int    `json:"gameDuration"`
			Participants []struct {
				PUUID        string `json:"puuid"`
				Win          bool   `json:"win"`
				TeamID       int    `json:"teamId"`
				ChampionID   int    `json:"championId"`
				TeamPosition string `json:"teamPosition"`
			} `json:"participants"`
		} `json:"info"`
	}
	err := c.get(ctx, regionalHost(route), "/lol/match/v5/matches/"+url.PathEscape(matchID), nil, &body)
	if errors.Is(err, ErrNotFound) {
		// A match that has not landed in the API yet is cached briefly so a
		// tight poll loop does not spend its rate limit re-asking.
		c.cacheMatch(matchID, Match{}, true, 30*time.Second)
		return Match{}, err
	}
	if err != nil {
		return Match{}, err
	}
	match := Match{
		MatchID:         body.Metadata.MatchID,
		GameID:          strconv.FormatInt(body.Info.GameID, 10),
		PlatformID:      strings.ToUpper(body.Info.PlatformID),
		QueueID:         body.Info.QueueID,
		StartedAt:       millis(firstNonZero(body.Info.StartStamp, body.Info.Creation)),
		EndedAt:         millis(body.Info.EndStamp),
		DurationSeconds: body.Info.Duration,
	}
	if match.EndedAt.IsZero() && !match.StartedAt.IsZero() && match.DurationSeconds > 0 {
		match.EndedAt = match.StartedAt.Add(time.Duration(match.DurationSeconds) * time.Second)
	}
	for _, p := range body.Info.Participants {
		match.Participants = append(match.Participants, MatchParticipant{PUUID: p.PUUID, Win: p.Win, TeamID: p.TeamID, ChampionID: p.ChampionID, Position: p.TeamPosition})
	}
	c.cacheMatch(matchID, match, false, c.matchTTL())
	return match, nil
}

func (c *Client) matchTTL() time.Duration {
	if c.MatchTTL <= 0 {
		return 6 * time.Hour
	}
	return c.MatchTTL
}

func (c *Client) cachedMatch(matchID string) (cachedMatch, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.cache[matchID]
	if !ok || c.now().After(entry.expiresAt) {
		return cachedMatch{}, false
	}
	return entry, true
}

func (c *Client) cacheMatch(matchID string, match Match, missing bool, ttl time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cache == nil {
		c.cache = map[string]cachedMatch{}
	}
	// Evicting expired entries here keeps the cache bounded without a sweeper.
	for key, entry := range c.cache {
		if c.now().After(entry.expiresAt) {
			delete(c.cache, key)
		}
	}
	c.cache[matchID] = cachedMatch{match: match, missing: missing, expiresAt: c.now().Add(ttl)}
}

// reserve spaces requests apart and refuses outright while Riot has told us to
// back off, so one 429 does not become a burst of them.
func (c *Client) reserve() (time.Duration, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	if now.Before(c.blockedTo) {
		return 0, RateLimitError{RetryAfter: c.blockedTo.Sub(now)}
	}
	wait := time.Duration(0)
	if now.Before(c.nextAt) {
		wait = c.nextAt.Sub(now)
	}
	c.nextAt = now.Add(wait + c.MinInterval)
	return wait, nil
}

func (c *Client) blockUntil(until time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if until.After(c.blockedTo) {
		c.blockedTo = until
	}
}

func (c *Client) get(ctx context.Context, host, path string, params url.Values, out any) error {
	if !c.Configured() {
		return ErrNotConfigured
	}
	if host == "" {
		return fmt.Errorf("riot: unknown region for %s", path)
	}
	for attempt := 0; ; attempt++ {
		wait, err := c.reserve()
		if err != nil {
			return err
		}
		if wait > 0 {
			if err := c.wait(ctx, wait); err != nil {
				return err
			}
		}
		err = c.getAttempt(ctx, host, path, params, out)
		var limited RateLimitError
		if !errors.As(err, &limited) || limited.KeyLimit() || attempt == 2 {
			return err
		}
		// Other calls can extend the block while this request is waiting.
		for {
			c.mu.Lock()
			remaining := c.blockedTo.Sub(c.now())
			c.mu.Unlock()
			if remaining <= 0 {
				break
			}
			if err := c.wait(ctx, remaining); err != nil {
				return err
			}
		}
	}
}

func (c *Client) wait(ctx context.Context, d time.Duration) error {
	if c.sleep != nil {
		return c.sleep(ctx, d)
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func (c *Client) getAttempt(ctx context.Context, host, path string, params url.Values, out any) error {
	endpoint := "https://" + host + path
	if c.BaseURL != "" {
		endpoint = strings.TrimRight(c.BaseURL, "/") + path
	}
	if len(params) > 0 {
		endpoint += "?" + params.Encode()
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	request.Header.Set("X-Riot-Token", c.APIKey)
	client := c.HTTPClient
	if client == nil {
		client = http.DefaultClient
	}
	response, err := client.Do(request)
	if err != nil {
		return fmt.Errorf("riot: %w", err)
	}
	defer response.Body.Close()
	switch {
	case response.StatusCode == http.StatusNotFound:
		return ErrNotFound
	case response.StatusCode == http.StatusTooManyRequests:
		retry := retryAfter(response.Header.Get("Retry-After"))
		c.blockUntil(c.now().Add(retry))
		return RateLimitError{RetryAfter: retry, Type: strings.ToLower(response.Header.Get("X-Rate-Limit-Type"))}
	case response.StatusCode >= 500:
		return fmt.Errorf("riot: upstream returned %d", response.StatusCode)
	case response.StatusCode != http.StatusOK:
		return fmt.Errorf("riot: unexpected status %d", response.StatusCode)
	}
	if err := json.NewDecoder(response.Body).Decode(out); err != nil {
		return fmt.Errorf("riot: decode response: %w", err)
	}
	return nil
}

func retryAfter(header string) time.Duration {
	seconds, err := strconv.Atoi(strings.TrimSpace(header))
	if err != nil || seconds <= 0 {
		return time.Second
	}
	return time.Duration(seconds) * time.Second
}

func regionalHost(route string) string {
	route = strings.ToLower(strings.TrimSpace(route))
	if route == "" {
		return ""
	}
	return route + ".api.riotgames.com"
}

func platformHost(platform string) string {
	platform = strings.ToLower(strings.TrimSpace(platform))
	if platform == "" {
		return ""
	}
	return platform + ".api.riotgames.com"
}

func millis(value int64) time.Time {
	if value <= 0 {
		return time.Time{}
	}
	return time.UnixMilli(value).UTC()
}

func firstNonZero(values ...int64) int64 {
	for _, value := range values {
		if value > 0 {
			return value
		}
	}
	return 0
}
