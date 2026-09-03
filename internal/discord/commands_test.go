package discord

import (
	"testing"

	"github.com/smithsps/ddbm-unified/internal/ports"
)

func TestGuildCommandsExposeRequiredSurface(t *testing.T) {
	commands := GuildCommands()
	want := map[string]bool{"give": false, "token": false, "balance": false, "daily": false, "bet": false}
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
