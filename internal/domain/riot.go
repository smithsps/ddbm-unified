package domain

import "time"

// Riot market polling states are separate from market state because they only
// track where the poller is in its own lifecycle.
const (
	RiotWatching  = "watching"
	RiotAwaiting  = "awaiting_result"
	RiotSettled   = "settled"
	RiotAbandoned = "abandoned"
)

// RiotAccount links a Discord member to one League account.
type RiotAccount struct {
	ID                                  int64
	GuildID, DiscordUserID, DisplayName string
	PUUID, GameName, TagLine            string
	PlatformID, RegionalRoute           string
	AutoWatch                           bool
	SpectatorStatus, LastError          string
	LastCheckedAt, NextPollAt           time.Time
}

// RiotMarket is the polling state for one auto-opened League market.
type RiotMarket struct {
	MarketID, GameID, MatchID      string
	PlatformID, RegionalRoute      string
	SubjectPUUID, State, LastError string
	TrackingMisses                 int
	GameStartedAt, GameEndedAt     time.Time
	NextPollAt, CreatedAt          time.Time
}

// RiotSubject is one linked member playing in a watched game.
type RiotSubject struct {
	PUUID, DiscordUserID, DisplayName, PlatformID string
	TeamID, ChampionID                            int
}

// RiotParticipant is one player in a watched game, tracked or not. Position
// is Match-v5's teamPosition, known only once the game has been settled.
type RiotParticipant struct {
	ChampionID, TeamID, Spell1ID, Spell2ID int
	Position                               string
}

// Positions are Match-v5's teamPosition values in board order, Top to Support.
var Positions = [5]string{"TOP", "JUNGLE", "MIDDLE", "BOTTOM", "UTILITY"}
