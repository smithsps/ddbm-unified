package domain

import "time"

type VoiceRoom struct {
	ChannelID, GuildID, OwnerID string
	EmptySweeps                 int
	CreatedAt                   time.Time
}

// Two consecutive empty sweeps distinguish an abandoned room from a startup snapshot gap.
const VoiceRoomEmptySweepsToDelete = 2

type VoiceSettings struct {
	CategoryID, HubChannelID string
	ChampionNames            bool
}

func OwnerRoomName(displayName string) string {
	name := []rune(displayName + "'s room")
	if len(name) > 100 {
		name = name[:100]
	}
	return string(name)
}
