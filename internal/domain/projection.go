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
