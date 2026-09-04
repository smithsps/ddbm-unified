package domain

import "time"

// BettingAlert is one member's opt-in to the betting alert role. It expires at
// the next economy-day boundary; RoleApplied records whether the Discord role
// was granted so a failed REST call can be retried.
type BettingAlert struct {
	GuildID     string
	UserID      string
	ExpiresAt   time.Time
	RoleApplied bool
}

// RecordHolder persists one betting-record winner until any old Discord role
// has been removed, which RoleUserID tracks.
type RecordHolder struct {
	GuildID    string
	Record     string
	UserID     string
	Metric     int64
	Details    string
	Active     bool
	RoleUserID string
}
