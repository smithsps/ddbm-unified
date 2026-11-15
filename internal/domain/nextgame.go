package domain

import "time"

const (
	NextGameWaiting  = "waiting"
	NextGameBound    = "bound"
	NextGameExpired  = "expired"
	NextGameCanceled = "canceled"
)

type NextGameMarket struct {
	MarketID, GuildID, SubjectUserID, SubjectPUUID, SubjectName, State string
	ExpiresAt, CreatedAt                                               time.Time
}
