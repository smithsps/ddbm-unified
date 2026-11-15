package discord

import (
	"testing"

	"github.com/bwmarrin/discordgo"
	"github.com/smithsps/ddbm-unified/internal/ports"
)

func TestGuildCommandsExposeRequiredSurface(t *testing.T) {
	commands := GuildCommands()
	want := map[string]bool{"give": false, "token": false, "balance": false, "daily": false, "admin": false, "bet": false, "room": false}
	for _, command := range commands {
		if _, ok := want[command.Name]; ok {
			want[command.Name] = true
		}
	}
	for name, found := range want {
		if !found {
			t.Errorf("missing /%s", name)
		}
	}
	bet := findCommand(t, commands, "bet")
	wantBet := map[string]bool{"prop": false, "place": false, "lock": false, "resolve": false, "confirm": false, "cancel": false}
	for _, option := range bet.Options {
		if _, ok := wantBet[option.Name]; ok {
			wantBet[option.Name] = true
		}
	}
	for name, found := range wantBet {
		if !found {
			t.Errorf("missing /bet %s", name)
		}
	}
	prop := findOption(t, bet.Options, "prop")
	if len(prop.Options) != 0 {
		t.Fatal("/bet prop must remain modal-only; slash options would be discarded")
	}
	admin := findCommand(t, commands, "admin")
	if admin.DefaultMemberPermissions == nil || *admin.DefaultMemberPermissions != int64(discordgo.PermissionAdministrator) {
		t.Fatalf("/admin permissions = %v, want Discord Administrator", admin.DefaultMemberPermissions)
	}
	for _, group := range []string{"economy", "markets", "riot", "roles", "voice"} {
		if got := findOption(t, admin.Options, group); got.Kind != ports.OptionSubcommandGroup {
			t.Fatalf("/admin %s kind = %q, want subcommand group", group, got.Kind)
		}
	}
	riot := findOption(t, admin.Options, "riot")
	link := findOption(t, riot.Options, "link")
	if len(link.Options) != 3 || !findOption(t, link.Options, "user").Required || !findOption(t, link.Options, "riot_id").Required || !findOption(t, link.Options, "platform").Required {
		t.Fatal("/admin riot link must require a member, Riot ID, and platform")
	}
	roles := findOption(t, admin.Options, "roles")
	if findOption(t, roles.Options, "create").Options[0].Kind != ports.OptionChannel || findOption(t, roles.Options, "add").Options[1].Kind != ports.OptionRole {
		t.Fatal("role-menu commands must use native channel and role options")
	}
	registered := discordCommands([]ports.Command{admin})
	if len(registered) != 1 || registered[0].DefaultMemberPermissions == nil || *registered[0].DefaultMemberPermissions != int64(discordgo.PermissionAdministrator) {
		t.Fatal("Discord registration did not preserve /admin permissions")
	}
	if len(registered[0].Options) != 5 {
		t.Fatal("Discord registration did not preserve the /admin command groups")
	}
	for _, option := range registered[0].Options {
		if option.Type != discordgo.ApplicationCommandOptionSubCommandGroup {
			t.Fatal("Discord registration did not preserve an /admin subcommand group")
		}
	}
}

func findCommand(t *testing.T, commands []ports.Command, name string) ports.Command {
	t.Helper()
	for _, command := range commands {
		if command.Name == name {
			return command
		}
	}
	t.Fatalf("command %q not found", name)
	return ports.Command{}
}

func findOption(t *testing.T, options []ports.CommandOption, name string) ports.CommandOption {
	t.Helper()
	for _, option := range options {
		if option.Name == name {
			return option
		}
	}
	t.Fatalf("option %q not found", name)
	return ports.CommandOption{}
}
