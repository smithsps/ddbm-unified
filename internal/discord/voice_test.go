package discord

import (
	"github.com/bwmarrin/discordgo"
	"github.com/smithsps/ddbm-unified/internal/ports"
	"testing"
)

func TestLockingDeniesConnectButKeepsTheRoomVisible(t *testing.T) {
	view, connect := int64(discordgo.PermissionViewChannel), int64(discordgo.PermissionVoiceConnect)
	allow, deny := everyoneOverwrite(view|connect, view, ports.VoiceLocked)
	if allow != view || deny != connect {
		t.Fatalf("allow=%d deny=%d", allow, deny)
	}
}

func TestHidingDeniesViewAndConnect(t *testing.T) {
	bits := int64(discordgo.PermissionViewChannel | discordgo.PermissionVoiceConnect)
	allow, deny := everyoneOverwrite(bits, 0, ports.VoiceHidden)
	if allow != 0 || deny != bits {
		t.Fatalf("allow=%d deny=%d", allow, deny)
	}
}

func TestOpeningRemovesOnlyTheVisibilityDenies(t *testing.T) {
	other := int64(discordgo.PermissionSendMessages)
	allow, deny := everyoneOverwrite(discordgo.PermissionManageChannels, other|discordgo.PermissionViewChannel|discordgo.PermissionVoiceConnect, ports.VoiceOpen)
	if deny != other || allow != discordgo.PermissionManageChannels {
		t.Fatalf("allow=%d deny=%d", allow, deny)
	}
	allow, deny = everyoneOverwrite(0, discordgo.PermissionVoiceConnect, ports.VoiceOpen)
	if allow != 0 || deny != 0 {
		t.Fatal("empty overwrite not cleared")
	}
}

func TestChannelOptionsCarryTheirChannelTypes(t *testing.T) {
	var found bool
	for _, command := range discordCommands(GuildCommands()) {
		if command.Name != "admin" {
			continue
		}
		for _, group := range command.Options {
			if group.Name != "voice" {
				continue
			}
			for _, sub := range group.Options {
				if sub.Name != "category" {
					continue
				}
				option := sub.Options[0]
				if !option.Required || option.Type != discordgo.ApplicationCommandOptionChannel || len(option.ChannelTypes) != 1 || option.ChannelTypes[0] != discordgo.ChannelTypeGuildCategory {
					t.Fatalf("option = %#v", option)
				}
				found = true
			}
		}
	}
	if !found {
		t.Fatal("missing voice category command")
	}
}

func TestVoiceStatesAreUnknownUntilTheGuildSnapshotArrives(t *testing.T) {
	state := discordgo.NewState()
	v := VoiceStates{State: state}
	assertUnknown := func() {
		t.Helper()
		if _, known := v.ChannelMemberCount("guild", "room"); known {
			t.Fatal("occupancy known without snapshot")
		}
		if _, known := v.MemberChannel("guild", "alice"); known {
			t.Fatal("member known without snapshot")
		}
	}
	assertUnknown()
	if err := state.GuildAdd(&discordgo.Guild{ID: "guild", Unavailable: true}); err != nil {
		t.Fatal(err)
	}
	assertUnknown()
	if err := state.GuildAdd(&discordgo.Guild{ID: "guild"}); err != nil {
		t.Fatal(err)
	}
	if n, known := v.ChannelMemberCount("guild", "room"); !known || n != 0 {
		t.Fatalf("snapshot count=%d known=%v", n, known)
	}
}

func TestVoiceStatesCountTheMembersInAChannel(t *testing.T) {
	state := discordgo.NewState()
	if err := state.GuildAdd(&discordgo.Guild{ID: "guild", VoiceStates: []*discordgo.VoiceState{
		{GuildID: "guild", ChannelID: "room", UserID: "alice"},
		{GuildID: "guild", ChannelID: "room", UserID: "bob"},
		{GuildID: "guild", ChannelID: "other", UserID: "carol"},
	}}); err != nil {
		t.Fatal(err)
	}
	v := VoiceStates{State: state}
	if n, known := v.ChannelMemberCount("guild", "room"); !known || n != 2 {
		t.Fatalf("count=%d known=%v", n, known)
	}
	if id, known := v.MemberChannel("guild", "alice"); !known || id != "room" {
		t.Fatalf("channel=%s known=%v", id, known)
	}
	if id, known := v.MemberChannel("guild", "absent"); !known || id != "" {
		t.Fatalf("absent channel=%s known=%v", id, known)
	}
}

func voiceAdminOption(t *testing.T, sub string) *discordgo.ApplicationCommandOption {
	t.Helper()
	for _, command := range discordCommands(GuildCommands()) {
		if command.Name != "admin" {
			continue
		}
		for _, group := range command.Options {
			if group.Name != "voice" {
				continue
			}
			for _, option := range group.Options {
				if option.Name == sub {
					return option.Options[0]
				}
			}
		}
	}
	t.Fatalf("missing voice %s command", sub)
	return nil
}

func TestTheHubOptionOnlyAcceptsVoiceChannels(t *testing.T) {
	option := voiceAdminOption(t, "hub")
	if option.Name != "channel" || !option.Required || option.Type != discordgo.ApplicationCommandOptionChannel || len(option.ChannelTypes) != 1 || option.ChannelTypes[0] != discordgo.ChannelTypeGuildVoice {
		t.Fatalf("option = %+v", option)
	}
}

func TestTheVoiceNamesToggleIsRegistered(t *testing.T) {
	option := voiceAdminOption(t, "names")
	if option.Name != "enabled" || !option.Required || option.Type != discordgo.ApplicationCommandOptionBoolean {
		t.Fatalf("option = %+v", option)
	}
}
