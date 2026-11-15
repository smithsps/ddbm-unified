package discord

import (
	"context"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/smithsps/ddbm-unified/internal/ports"
)

func TestImmediateResponseUsesModalForPropAndCustom(t *testing.T) {
	prop := immediateResponse(ports.Interaction{Kind: ports.InteractionCommand, Command: "bet", Subcommand: "prop"})
	if prop.Kind != ports.ResponseModal || prop.Modal == nil || prop.Modal.CustomID != "ddbm.bet|prop" {
		t.Fatalf("prop response = %#v", prop)
	}
	id := MarketIdentity{MarketID: "7", Nonce: "persisted"}
	side := immediateResponse(ports.Interaction{Kind: ports.InteractionComponent, CustomID: id.CustomID("custom", "lose")})
	if side.Kind != ports.ResponseModal || side.Modal == nil {
		t.Fatalf("side response = %#v", side)
	}
	action, ok := ParseMarketCustomID(side.Modal.CustomID)
	if !ok || action.Identity != id || action.Action != "place" || action.Value != "lose" {
		t.Fatalf("side modal custom id = %q", side.Modal.CustomID)
	}
	deferResponse := immediateResponse(ports.Interaction{Kind: ports.InteractionCommand, Command: "daily"})
	if deferResponse.Kind != ports.ResponseDefer || !deferResponse.Ephemeral {
		t.Fatalf("non-modal response = %#v", deferResponse)
	}
}

func TestImmediateResponseUpdatesInPlaceForRoleToggle(t *testing.T) {
	menu := RoleMenuIdentity{MenuID: "menu", Nonce: "nonce"}
	toggle := immediateResponse(ports.Interaction{Kind: ports.InteractionComponent, CustomID: menu.CustomID("toggle", "role")})
	if toggle.Kind != ports.ResponseDeferUpdate {
		t.Fatalf("toggle response = %#v, want ResponseDeferUpdate", toggle)
	}
	open := immediateResponse(ports.Interaction{Kind: ports.InteractionComponent, CustomID: menu.CustomID("open", "")})
	if open.Kind != ports.ResponseDefer || !open.Ephemeral {
		t.Fatalf("open response = %#v, want a fresh ephemeral defer", open)
	}
}

func TestParseInteractionFlattensNestedCommandOptions(t *testing.T) {
	event := &discordgo.InteractionCreate{Interaction: &discordgo.Interaction{
		ID: "interaction", AppID: "application", GuildID: "guild", ChannelID: "channel", Token: "token",
		Type:   discordgo.InteractionApplicationCommand,
		Member: &discordgo.Member{Nick: "display", User: &discordgo.User{ID: "user", Username: "name"}},
		Data: discordgo.ApplicationCommandInteractionData{Name: "bet", Options: []*discordgo.ApplicationCommandInteractionDataOption{{
			Name: "place", Type: discordgo.ApplicationCommandOptionSubCommand,
			Options: []*discordgo.ApplicationCommandInteractionDataOption{
				{Name: "market", Type: discordgo.ApplicationCommandOptionString, Value: "42"},
				{Name: "amount", Type: discordgo.ApplicationCommandOptionInteger, Value: float64(25)},
			},
		}}},
	}}
	interaction, err := ParseInteraction(event)
	if err != nil {
		t.Fatal(err)
	}
	if interaction.Kind != ports.InteractionCommand || interaction.Command != "bet" || interaction.Subcommand != "place" {
		t.Fatalf("command data = %#v", interaction)
	}
	if interaction.Options["market"] != "42" || interaction.Options["amount"] != "25" {
		t.Fatalf("options = %#v", interaction.Options)
	}
	if interaction.User.ID != "user" || interaction.User.DisplayName != "display" {
		t.Fatalf("user = %#v", interaction.User)
	}
}

func TestParseInteractionRetainsSubcommandGroup(t *testing.T) {
	event := &discordgo.InteractionCreate{Interaction: &discordgo.Interaction{
		ID: "interaction", AppID: "application", GuildID: "guild", ChannelID: "channel", Token: "token",
		Type: discordgo.InteractionApplicationCommand,
		Data: discordgo.ApplicationCommandInteractionData{Name: "admin", Options: []*discordgo.ApplicationCommandInteractionDataOption{{
			Name: "riot", Type: discordgo.ApplicationCommandOptionSubCommandGroup,
			Options: []*discordgo.ApplicationCommandInteractionDataOption{{
				Name: "set", Type: discordgo.ApplicationCommandOptionSubCommand,
				Options: []*discordgo.ApplicationCommandInteractionDataOption{{Name: "riot_id", Type: discordgo.ApplicationCommandOptionString, Value: "Name#TAG"}},
			}},
		}}},
	}}
	interaction, err := ParseInteraction(event)
	if err != nil {
		t.Fatal(err)
	}
	if interaction.Command != "admin" || interaction.SubcommandGroup != "riot" || interaction.Subcommand != "set" || interaction.Options["riot_id"] != "Name#TAG" {
		t.Fatalf("command data = %#v", interaction)
	}
}

func TestDispatcherInvokesHandlerOnlyAfterDeferredAcknowledgement(t *testing.T) {
	called := make(chan ports.Interaction, 1)
	client := &recordingDiscord{}
	dispatcher := Dispatcher{Discord: client, Handler: handlerFunc(func(_ context.Context, interaction ports.Interaction) error {
		called <- interaction
		return nil
	})}
	event := &discordgo.InteractionCreate{Interaction: &discordgo.Interaction{
		ID: "interaction", AppID: "application", Token: "token", Type: discordgo.InteractionApplicationCommand,
		Data: discordgo.ApplicationCommandInteractionData{Name: "daily"},
	}}
	if err := dispatcher.Handle(t.Context(), event); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-called:
		if !client.acknowledged || got.Command != "daily" {
			t.Fatalf("handler called before acknowledgement or wrong interaction: %#v", got)
		}
		if client.response.Kind != ports.ResponseDefer || !client.response.Ephemeral {
			t.Fatalf("acknowledgement = %#v", client.response)
		}
	case <-time.After(time.Second):
		t.Fatal("handler was not called")
	}
}

type handlerFunc func(context.Context, ports.Interaction) error

func (f handlerFunc) HandleDiscordInteraction(ctx context.Context, interaction ports.Interaction) error {
	return f(ctx, interaction)
}

type recordingDiscord struct {
	memoryDiscord
	acknowledged bool
	response     ports.Response
}

func (r *recordingDiscord) Acknowledge(_ context.Context, _ ports.Interaction, response ports.Response) error {
	r.acknowledged = true
	r.response = response
	return nil
}

func (*recordingDiscord) ListGuildRoles(context.Context, string) ([]ports.Role, error) {
	return nil, nil
}
func (*recordingDiscord) AddGuildMemberRole(context.Context, string, string, string) error {
	return nil
}
func (*recordingDiscord) RemoveGuildMemberRole(context.Context, string, string, string) error {
	return nil
}
