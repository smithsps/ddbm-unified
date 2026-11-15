package domain

import "time"

type GuildMember struct {
	GuildID, UserID, DisplayName string
	JoinedAt, UpdatedAt          time.Time
}

type MarketProjection struct {
	MarketID, ChannelID, MessageID, Nonce, Status, LastError string
	DesiredRevision, AppliedRevision, Attempt                int
	NextRetryAt                                              time.Time
}

type RollupEntry struct {
	MarketID, GuildID, Day, Text   string
	Staked                         int64
	CreatedAt                      time.Time
	Part, Position, FoldedRevision int
}

type RollupProjection struct {
	GuildID, Day, ChannelID, MessageID, Nonce, Status, LastError string
	Part, Revision, AppliedRevision, Attempt                     int
	NextRetryAt                                                  time.Time
}

type MarketPing struct{ ChannelID, MessageID string }
