package discord

import "github.com/bwmarrin/discordgo"

type VoiceStates struct{ State *discordgo.State }

func (v VoiceStates) ChannelMemberCount(guildID, channelID string) (int, bool) {
	if v.State == nil {
		return 0, false
	}
	guild, err := v.State.Guild(guildID)
	if err != nil {
		return 0, false
	}
	// Guild returns a mutable pointer; hold the state lock while reading its snapshot.
	v.State.RLock()
	defer v.State.RUnlock()
	if guild.Unavailable {
		return 0, false
	}
	count := 0
	for _, state := range guild.VoiceStates {
		if state.ChannelID == channelID {
			count++
		}
	}
	return count, true
}

func (v VoiceStates) MemberChannel(guildID, userID string) (string, bool) {
	if v.State == nil {
		return "", false
	}
	guild, err := v.State.Guild(guildID)
	if err != nil {
		return "", false
	}
	v.State.RLock()
	defer v.State.RUnlock()
	if guild.Unavailable {
		return "", false
	}
	for _, state := range guild.VoiceStates {
		if state.UserID == userID {
			return state.ChannelID, true
		}
	}
	return "", true
}
