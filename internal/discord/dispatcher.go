package discord

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/smithsps/ddbm-unified/internal/ports"
)

// Dispatcher handles the short-lived gateway half of an interaction. It never
// waits for business work before acknowledging Discord. Acknowledged work is
// passed to Handler on a detached, bounded context.
type Dispatcher struct {
	Discord        ports.Discord
	Handler        ports.Handler
	HandlerTimeout time.Duration
}

func (d Dispatcher) Handle(ctx context.Context, event *discordgo.InteractionCreate) error {
	interaction, err := ParseInteraction(event)
	if err != nil {
		return err
	}
	response := immediateResponse(interaction)
	if err := d.Discord.Acknowledge(ctx, interaction, response); err != nil {
		return fmt.Errorf("acknowledge Discord interaction: %w", err)
	}
	// Opening a modal is itself the full interaction response. The eventual
	// modal submit contains the amount/details and is what reaches the handler.
	if response.Kind == ports.ResponseModal || d.Handler == nil {
		return nil
	}
	timeout := d.HandlerTimeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	go func() {
		workCtx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		// Error handling belongs to the application/logger. Discord has already
		// received an acknowledgement, so returning it to the gateway is useless.
		_ = d.Handler.HandleDiscordInteraction(workCtx, interaction)
	}()
	return nil
}

func immediateResponse(interaction ports.Interaction) ports.Response {
	if interaction.Kind == ports.InteractionCommand && interaction.Command == "bet" && interaction.Subcommand == "prop" {
		return propModal()
	}
	if interaction.Kind == ports.InteractionComponent {
		if strings.HasPrefix(interaction.CustomID, "ddbm.admin-confirm|") {
			return ports.Response{Kind: ports.ResponseDeferUpdate}
		}
		if action, ok := ParseMarketCustomID(interaction.CustomID); ok {
			switch action.Action {
			case "custom":
				return amountModal(action)
			case "quick", "daily":
				return ports.Response{Kind: ports.ResponseDeferUpdate}
			}
		}
		// A role toggle lives on the private panel the "open" click created, so
		// the ack must update that same message rather than spawn another one.
		if action, ok := ParseRoleMenuCustomID(interaction.CustomID); ok && action.Action == "toggle" {
			return ports.Response{Kind: ports.ResponseDeferUpdate}
		}
	}
	return ports.Response{Kind: ports.ResponseDefer, Ephemeral: true}
}

func amountModal(action MarketAction) ports.Response {
	return ports.Response{
		Kind: ports.ResponseModal,
		Modal: &ports.Modal{
			CustomID: action.Identity.CustomID("place", action.Value),
			Title:    "Place a bet",
			Inputs: []ports.TextInput{{
				ID: "amount", Label: "Coins", Placeholder: "e.g. 100", Required: true,
			}},
		},
	}
}

func propModal() ports.Response {
	return ports.Response{
		Kind: ports.ResponseModal,
		Modal: &ports.Modal{
			CustomID: "ddbm.bet|prop",
			Title:    "Create a prop market",
			Inputs: []ports.TextInput{
				{ID: "title", Label: "Question", Placeholder: "What are we betting on?", Required: true, Paragraph: true},
				{ID: "option_yes", Label: "First option", Placeholder: "Yes", Required: true},
				{ID: "option_no", Label: "Second option", Placeholder: "No", Required: true},
				{ID: "locks_in", Label: "Lock in minutes", Placeholder: "60", Required: true},
			},
		},
	}
}

// ParseInteraction converts a discordgo payload into the dependency-free port
// DTO. It intentionally supports command options nested under a subcommand or
// subcommand group, component values, and modal text inputs.
func ParseInteraction(event *discordgo.InteractionCreate) (ports.Interaction, error) {
	if event == nil || event.Interaction == nil {
		return ports.Interaction{}, fmt.Errorf("nil interaction")
	}
	i := event.Interaction
	interaction := ports.Interaction{
		ID:            i.ID,
		ApplicationID: i.AppID,
		Token:         i.Token,
		GuildID:       i.GuildID,
		ChannelID:     i.ChannelID,
		Options:       map[string]string{},
		Values:        map[string]string{},
	}
	if i.Member != nil && i.Member.User != nil {
		interaction.User = ports.User{ID: i.Member.User.ID, Username: i.Member.User.Username, DisplayName: i.Member.Nick}
	} else if i.User != nil {
		interaction.User = ports.User{ID: i.User.ID, Username: i.User.Username, DisplayName: i.User.Username}
	}
	switch i.Type {
	case discordgo.InteractionApplicationCommand:
		interaction.Kind = ports.InteractionCommand
		data := i.ApplicationCommandData()
		interaction.Command = data.Name
		interaction.Subcommand = flattenCommandOptions(data.Options, interaction.Options)
		for _, option := range data.Options {
			if option.Type == discordgo.ApplicationCommandOptionSubCommandGroup {
				interaction.SubcommandGroup = option.Name
				break
			}
		}
	case discordgo.InteractionMessageComponent:
		interaction.Kind = ports.InteractionComponent
		data := i.MessageComponentData()
		interaction.CustomID = data.CustomID
		for index, value := range data.Values {
			interaction.Values[strconv.Itoa(index)] = value
		}
	case discordgo.InteractionModalSubmit:
		interaction.Kind = ports.InteractionModal
		data := i.ModalSubmitData()
		interaction.CustomID = data.CustomID
		for _, component := range data.Components {
			collectModalValues(component, interaction.Values)
		}
	default:
		return ports.Interaction{}, fmt.Errorf("unsupported Discord interaction type %d", i.Type)
	}
	return interaction, nil
}

func flattenCommandOptions(options []*discordgo.ApplicationCommandInteractionDataOption, values map[string]string) string {
	var subcommand string
	for _, option := range options {
		switch option.Type {
		case discordgo.ApplicationCommandOptionSubCommand, discordgo.ApplicationCommandOptionSubCommandGroup:
			if subcommand == "" || option.Type == discordgo.ApplicationCommandOptionSubCommand {
				subcommand = option.Name
			}
			if nested := flattenCommandOptions(option.Options, values); nested != "" {
				subcommand = nested
			}
		default:
			values[option.Name] = fmt.Sprint(option.Value)
		}
	}
	return subcommand
}

func collectModalValues(component discordgo.MessageComponent, values map[string]string) {
	switch c := component.(type) {
	case discordgo.ActionsRow:
		for _, child := range c.Components {
			collectModalValues(child, values)
		}
	case *discordgo.ActionsRow:
		for _, child := range c.Components {
			collectModalValues(child, values)
		}
	case discordgo.TextInput:
		values[c.CustomID] = c.Value
	case *discordgo.TextInput:
		values[c.CustomID] = c.Value
	}
}
