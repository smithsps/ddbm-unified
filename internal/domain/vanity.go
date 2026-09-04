package domain

import (
	"fmt"
	"time"
)

type VanityType string

const (
	VanityCarry    VanityType = "carry"
	VanityLeader   VanityType = "leader"
	VanityStreamer VanityType = "streamer"
	VanityToxic    VanityType = "toxic"
)

type VanityLimit struct{ Daily, Weekly int }

type VanityClaimRequest struct {
	GuildID, GiverID, RecipientID string
	Type                          VanityType
	RequestKey                    string
	Now                           time.Time
}

// VanityLeaderboardEntry is a member ranked by tokens received. The longer
// name avoids colliding with VanityLeader, the existing vanity-token kind.
type VanityLeaderboardEntry struct {
	UserID string
	Claims int
}

func (r VanityClaimRequest) Valid() error {
	if r.GuildID == "" || r.GiverID == "" || r.RecipientID == "" || r.RequestKey == "" {
		return fmt.Errorf("guild, giver, recipient, and request key are required")
	}
	if r.GiverID == r.RecipientID {
		return fmt.Errorf("giver and recipient must differ")
	}
	_, err := r.Type.Limit()
	return err
}

func (v VanityType) Limit() (VanityLimit, error) {
	switch v {
	case VanityCarry:
		return VanityLimit{Daily: 3}, nil
	case VanityLeader:
		return VanityLimit{Daily: 1, Weekly: 3}, nil
	case VanityStreamer:
		return VanityLimit{Daily: 3}, nil
	case VanityToxic:
		return VanityLimit{Daily: 1, Weekly: 3}, nil
	default:
		return VanityLimit{}, fmt.Errorf("unknown vanity type %q", v)
	}
}

// DefaultResetHour is the UTC hour the economy day turns over when nothing
// configures it. The legacy Elixir app used 11:00 UTC; this rewrite defaults
// to 09:00 and lets DAILY_RESET_HOUR override it.
const DefaultResetHour = 9

// WindowStart returns the start of the daily or weekly window containing t.
// Weekly windows start on Monday at the same hour. Out-of-range hours fall
// back to DefaultResetHour so a bad value can never shift the ledger.
func WindowStart(t time.Time, resetHour int, weekly bool) time.Time {
	if resetHour < 0 || resetHour > 23 {
		resetHour = DefaultResetHour
	}
	t = t.UTC()
	start := time.Date(t.Year(), t.Month(), t.Day(), resetHour, 0, 0, 0, time.UTC)
	if t.Before(start) {
		start = start.AddDate(0, 0, -1)
	}
	if !weekly {
		return start
	}
	days := (int(start.Weekday()) + 6) % 7 // Monday == 0
	return start.AddDate(0, 0, -days)
}

func CanClaimVanity(kind VanityType, daily, weekly int) bool {
	limit, err := kind.Limit()
	return err == nil && daily < limit.Daily && (limit.Weekly == 0 || weekly < limit.Weekly)
}
