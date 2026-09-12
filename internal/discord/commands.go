package discord

import "github.com/smithsps/ddbm-unified/internal/ports"

// GuildCommands is the complete, declarative guild-command set. Keeping it
// data-only makes registration idempotent and lets it be reviewed/tested
// without a Discord connection.
func GuildCommands() []ports.Command {
	return []ports.Command{
		{
			Name: "give", Description: "Give a vanity token to a member",
			Options: []ports.CommandOption{
				{Name: "user", Description: "Member receiving the token", Kind: ports.OptionUser, Required: true},
				{Name: "token", Description: "Token to give", Kind: ports.OptionString, Required: true,
					Choices: tokenChoices()},
			},
		},
		{
			Name: "token", Description: "Check token balances and leaderboards",
			Options: []ports.CommandOption{
				{Name: "check", Description: "Show your token balances", Kind: ports.OptionSubcommand},
				{Name: "leaderboard", Description: "Show a token leaderboard", Kind: ports.OptionSubcommand,
					Options: []ports.CommandOption{{Name: "token", Description: "Optional token type", Kind: ports.OptionString, Choices: tokenChoices()}}},
			},
		},
		{Name: "balance", Description: "Show your coin balance"},
		{Name: "daily", Description: "Claim your daily coins"},
		{
			Name: "bet", Description: "Create, place, and manage bets",
			Options: []ports.CommandOption{
				// prop is deliberately modal-only. The dispatcher opens its modal
				// before invoking application code, so required slash options here
				// would be collected then discarded.
				{Name: "prop", Description: "Create a custom prop market", Kind: ports.OptionSubcommand},
				{Name: "place", Description: "Place a bet by market ID", Kind: ports.OptionSubcommand,
					Options: []ports.CommandOption{
						{Name: "market", Description: "Market ID", Kind: ports.OptionString, Required: true},
						{Name: "side", Description: "Which side", Kind: ports.OptionString, Required: true, Choices: sideChoices()},
						{Name: "amount", Description: "Coins to bet", Kind: ports.OptionInteger, Required: true},
					}},
				{Name: "lock", Description: "Lock a market", Kind: ports.OptionSubcommand,
					Options: []ports.CommandOption{{Name: "market", Description: "Market ID", Kind: ports.OptionString, Required: true}}},
				{Name: "resolve", Description: "Resolve a market", Kind: ports.OptionSubcommand,
					Options: []ports.CommandOption{
						{Name: "market", Description: "Market ID", Kind: ports.OptionString, Required: true},
						{Name: "outcome", Description: "Winning side", Kind: ports.OptionString, Required: true, Choices: sideChoices()},
					}},
				{Name: "confirm", Description: "Confirm a pending resolution", Kind: ports.OptionSubcommand,
					Options: []ports.CommandOption{{Name: "market", Description: "Market ID", Kind: ports.OptionString, Required: true}}},
				{Name: "cancel", Description: "Cancel and refund a market", Kind: ports.OptionSubcommand,
					Options: []ports.CommandOption{{Name: "market", Description: "Market ID", Kind: ports.OptionString, Required: true}}},
				{Name: "alerts", Description: "Get pinged when a market opens today", Kind: ports.OptionSubcommand,
					Options: []ports.CommandOption{{Name: "state", Description: "On until the day resets, or off", Kind: ports.OptionString, Required: true,
						Choices: []ports.Choice{{Name: "On", Value: "on"}, {Name: "Off", Value: "off"}}}}},
				{Name: "records", Description: "Show the current League betting record holders", Kind: ports.OptionSubcommand},
			},
		},
	}
}

func tokenChoices() []ports.Choice {
	return []ports.Choice{
		{Name: "Carry", Value: "carry"},
		{Name: "Leader", Value: "leader"},
		{Name: "Streamer", Value: "streamer"},
		{Name: "Toxic", Value: "toxic"},
		{Name: "Voyeurcus", Value: "voyeurcus"},
	}
}

func sideChoices() []ports.Choice {
	return []ports.Choice{{Name: "First option", Value: "win"}, {Name: "Second option", Value: "lose"}}
}
