package discord

import (
	"github.com/bwmarrin/discordgo"
	"github.com/smithsps/ddbm-unified/internal/ports"
)

// GuildCommands is the complete, declarative guild-command set. Keeping it
// data-only makes registration idempotent and lets it be reviewed/tested
// without a Discord connection.
func GuildCommands() []ports.Command {
	return []ports.Command{
		{Name: "room", Description: "Create and manage your temporary voice room", Options: []ports.CommandOption{
			{Name: "create", Description: "Create your voice room", Kind: ports.OptionSubcommand, Options: []ports.CommandOption{
				{Name: "name", Description: "Room name (leave blank for a random one)", Kind: ports.OptionString},
				{Name: "limit", Description: "Member limit from 1 to 99", Kind: ports.OptionInteger},
				{Name: "visibility", Description: "Who can see and join", Kind: ports.OptionString, Choices: voiceChoices()},
			}},
			{Name: "visibility", Description: "Change your room's visibility", Kind: ports.OptionSubcommand, Options: []ports.CommandOption{{Name: "mode", Description: "Who can see and join", Kind: ports.OptionString, Required: true, Choices: voiceChoices()}}},
			{Name: "invite", Description: "Let a member see and join your room", Kind: ports.OptionSubcommand, Options: []ports.CommandOption{{Name: "user", Description: "Member to invite", Kind: ports.OptionUser, Required: true}}},
		}},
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
			Name:                     "admin",
			Description:              "Administrative controls",
			DefaultMemberPermissions: administratorPermissions(),
			Options:                  adminOptions(),
		},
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

func adminOptions() []ports.CommandOption {
	return []ports.CommandOption{
		{Name: "voice", Description: "Configure temporary voice rooms", Kind: ports.OptionSubcommandGroup, Options: []ports.CommandOption{
			{Name: "category", Description: "Choose the category for new voice rooms", Kind: ports.OptionSubcommand, Options: []ports.CommandOption{{Name: "channel", Description: "Rooms category", Kind: ports.OptionChannel, Required: true, ChannelKinds: []ports.ChannelKind{ports.ChannelCategory}}}},
			{Name: "hub", Description: "Choose the channel that creates rooms", Kind: ports.OptionSubcommand, Options: []ports.CommandOption{{Name: "channel", Description: "Hub voice channel", Kind: ports.OptionChannel, Required: true, ChannelKinds: []ports.ChannelKind{ports.ChannelVoice}}}},
			{Name: "names", Description: "Choose whether rooms get champion names", Kind: ports.OptionSubcommand, Options: []ports.CommandOption{{Name: "enabled", Description: "Use champion names", Kind: ports.OptionBoolean, Required: true}}},
			{Name: "disable", Description: "Disable new voice rooms", Kind: ports.OptionSubcommand},
		}},
		{Name: "economy", Description: "Coin adjustments", Kind: ports.OptionSubcommandGroup, Options: []ports.CommandOption{
			{Name: "adjust", Description: "Adjust a member's balance", Kind: ports.OptionSubcommand, Options: []ports.CommandOption{
				{Name: "user", Description: "Member to adjust", Kind: ports.OptionUser, Required: true},
				{Name: "amount", Description: "Positive or negative coins", Kind: ports.OptionInteger, Required: true},
				{Name: "reason", Description: "Why this adjustment is needed", Kind: ports.OptionString, Required: true},
			}},
		}},
		{Name: "markets", Description: "Market administration", Kind: ports.OptionSubcommandGroup, Options: []ports.CommandOption{
			{Name: "list", Description: "List recent markets", Kind: ports.OptionSubcommand},
			{Name: "recover", Description: "Repost a market board", Kind: ports.OptionSubcommand, Options: []ports.CommandOption{
				{Name: "market", Description: "Market ID", Kind: ports.OptionString, Required: true},
				{Name: "reason", Description: "Why recovery is needed", Kind: ports.OptionString, Required: true},
			}},
		}},
		{Name: "riot", Description: "League account links", Kind: ports.OptionSubcommandGroup, Options: []ports.CommandOption{
			{Name: "list", Description: "List tracked League accounts", Kind: ports.OptionSubcommand},
			{Name: "link", Description: "Add a tracked Riot account", Kind: ports.OptionSubcommand, Options: []ports.CommandOption{
				{Name: "user", Description: "Member to link", Kind: ports.OptionUser, Required: true},
				{Name: "riot_id", Description: "Riot ID, for example Name#TAG", Kind: ports.OptionString, Required: true},
				{Name: "platform", Description: "League platform, for example NA1", Kind: ports.OptionString, Required: true},
			}},
			{Name: "watch", Description: "Enable or disable account watching", Kind: ports.OptionSubcommand, Options: []ports.CommandOption{
				{Name: "puuid", Description: "Account PUUID from /admin riot list", Kind: ports.OptionString, Required: true},
				{Name: "enabled", Description: "Whether to auto-watch", Kind: ports.OptionBoolean, Required: true},
			}},
			{Name: "unlink", Description: "Remove a tracked Riot account", Kind: ports.OptionSubcommand, Options: []ports.CommandOption{{Name: "puuid", Description: "Account PUUID from /admin riot list", Kind: ports.OptionString, Required: true}}},
		}},
		{Name: "roles", Description: "Self-service role menus", Kind: ports.OptionSubcommandGroup, Options: []ports.CommandOption{
			{Name: "list", Description: "List menus or one menu's options", Kind: ports.OptionSubcommand, Options: []ports.CommandOption{{Name: "menu", Description: "Optional menu ID", Kind: ports.OptionString}}},
			{Name: "create", Description: "Create a role menu", Kind: ports.OptionSubcommand, Options: []ports.CommandOption{
				{Name: "channel", Description: "Channel to post in", Kind: ports.OptionChannel, Required: true},
				{Name: "title", Description: "Menu title", Kind: ports.OptionString, Required: true},
				{Name: "description", Description: "Optional menu description", Kind: ports.OptionString},
			}},
			{Name: "add", Description: "Add a role to a menu", Kind: ports.OptionSubcommand, Options: []ports.CommandOption{
				{Name: "menu", Description: "Menu ID", Kind: ports.OptionString, Required: true},
				{Name: "role", Description: "Role to add", Kind: ports.OptionRole, Required: true},
				{Name: "label", Description: "Button label", Kind: ports.OptionString, Required: true},
				{Name: "emoji", Description: "Optional unicode emoji", Kind: ports.OptionString},
			}},
			{Name: "remove", Description: "Remove a role-menu option", Kind: ports.OptionSubcommand, Options: []ports.CommandOption{
				{Name: "menu", Description: "Menu ID", Kind: ports.OptionString, Required: true},
				{Name: "option", Description: "Option ID from /admin roles list", Kind: ports.OptionInteger, Required: true},
			}},
			{Name: "publish", Description: "Post or refresh a role menu", Kind: ports.OptionSubcommand, Options: []ports.CommandOption{{Name: "menu", Description: "Menu ID", Kind: ports.OptionString, Required: true}}},
			{Name: "delete", Description: "Delete a role menu", Kind: ports.OptionSubcommand, Options: []ports.CommandOption{{Name: "menu", Description: "Menu ID", Kind: ports.OptionString, Required: true}}},
		}},
	}
}

func administratorPermissions() *int64 {
	permissions := int64(discordgo.PermissionAdministrator)
	return &permissions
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

func voiceChoices() []ports.Choice {
	return []ports.Choice{{Name: "Open", Value: "open"}, {Name: "Locked", Value: "locked"}, {Name: "Hidden", Value: "hidden"}}
}
