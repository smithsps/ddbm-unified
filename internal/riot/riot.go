// Package riot is a small client for the three Riot endpoints League
// auto-betting needs: Account-v1 to resolve a Riot ID, Spectator-v5 to see a
// live game, and Match-v5 to read its result.
package riot

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

var (
	ErrNotFound      = errors.New("riot: not found")
	ErrNotConfigured = errors.New("riot: no API key configured")
)

// RateLimitError carries Riot's retry delay and classifies with errors.Is.
type RateLimitError struct {
	RetryAfter time.Duration
	Type       string
}

// KeyLimit reports limits on our key, where retrying before the window resets
// is pointless. Anything else is Riot's own throttling, which usually clears
// within seconds.
func (e RateLimitError) KeyLimit() bool { return e.Type == "application" || e.Type == "method" }

func (e RateLimitError) Error() string {
	if e.Type != "" {
		return fmt.Sprintf("riot: rate limited (%s); retry after %s", e.Type, e.RetryAfter)
	}
	return fmt.Sprintf("riot: rate limited; retry after %s", e.RetryAfter)
}

// ErrRateLimited matches any RateLimitError.
var ErrRateLimited = errors.New("riot: rate limited")

func (e RateLimitError) Is(target error) bool { return target == ErrRateLimited }

// Account is a Riot account as returned by Account-v1.
type Account struct{ PUUID, GameName, TagLine string }

func (a Account) RiotID() string {
	if a.TagLine == "" {
		return a.GameName
	}
	return a.GameName + "#" + a.TagLine
}

// LiveGame is a game in progress, from Spectator-v5.
type LiveGame struct {
	GameID, PlatformID, MatchID string
	QueueID                     int
	StartedAt                   time.Time
	Participants                []LiveParticipant
}

type LiveParticipant struct {
	PUUID                                  string
	TeamID, ChampionID, Spell1ID, Spell2ID int
}

// Match is a finished game, from Match-v5.
type Match struct {
	MatchID, GameID, PlatformID string
	QueueID                     int
	StartedAt, EndedAt          time.Time
	DurationSeconds             int
	Participants                []MatchParticipant
}

type MatchParticipant struct {
	PUUID              string
	Win                bool
	TeamID, ChampionID int
	// Position is Riot's teamPosition; empty in modes without lanes.
	Position string
}

// Result reports the outcome for one participant, and whether they were in it.
func (m Match) Result(puuids ...string) (won bool, found bool) {
	for _, participant := range m.Participants {
		for _, puuid := range puuids {
			if puuid != "" && participant.PUUID == puuid {
				return participant.Win, true
			}
		}
	}
	return false, false
}

// Remake reports a game too short to count. Riot returns these with a real
// result, but the community treats them as a no-game: stakes are refunded.
func (m Match) Remake(minimum time.Duration) bool {
	return m.DurationSeconds <= 0 || time.Duration(m.DurationSeconds)*time.Second < minimum
}

// routes maps a League platform to its regional routing value.
var routes = map[string]string{
	"NA1": "AMERICAS", "BR1": "AMERICAS", "LA1": "AMERICAS", "LA2": "AMERICAS",
	"KR": "ASIA", "JP1": "ASIA",
	"EUN1": "EUROPE", "EUW1": "EUROPE", "TR1": "EUROPE", "RU": "EUROPE",
	"OC1": "SEA", "PH2": "SEA", "SG2": "SEA", "TH2": "SEA", "TW2": "SEA", "VN2": "SEA",
}

// RegionalRoute returns the routing value for a platform, or "" if unknown.
func RegionalRoute(platform string) string {
	return routes[strings.ToUpper(strings.TrimSpace(platform))]
}

// Platforms lists the supported platform IDs, for the admin UI.
func Platforms() []string {
	out := make([]string, 0, len(routes))
	for platform := range routes {
		out = append(out, platform)
	}
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j] < out[j-1]; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}
