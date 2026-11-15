package domain

import "time"

type VoiceRoom struct {
	ChannelID, GuildID, OwnerID string
	EmptySweeps                 int
	CreatedAt                   time.Time
}

// Two consecutive empty sweeps distinguish an abandoned room from a startup snapshot gap.
const VoiceRoomEmptySweepsToDelete = 2
