package commands

import (
	"github.com/bwmarrin/discordgo"
)

var (
	Commands = []*discordgo.ApplicationCommand{
		{
			Name:        "kudos",
			Description: "Kudo Commands",
			Options: []*discordgo.ApplicationCommandOption{
				{
					Name:        "check",
					Description: "Get my kudos",
					Type:        discordgo.ApplicationCommandOptionSubCommand,
				},
				{
					Name:        "give",
					Description: "Give kudo",
					Options: []*discordgo.ApplicationCommandOption{
						{
							Name:         "user",
							Description:  "Streaming user",
							Type:         discordgo.ApplicationCommandOptionUser,
							Required:     true,
							Autocomplete: true,
						},
					},
					Type: discordgo.ApplicationCommandOptionSubCommand,
				},
			},
		},
		{
			Name: "Give Kudo",
			Type: discordgo.UserApplicationCommand,
		},
		{
			Name:        "token",
			Description: "Token Commands",
			Options: []*discordgo.ApplicationCommandOption{
				{
					Name:        "create-token",
					Description: "Get my kudos",
					Type:        discordgo.ApplicationCommandOptionSubCommand,
					Options: []*discordgo.ApplicationCommandOption{
						{
							Name:         "user",
							Description:  "User to change tokens of",
							Type:         discordgo.ApplicationCommandOptionUser,
							Required:     true,
							Autocomplete: true,
						},
						{
							Type:        discordgo.ApplicationCommandOptionString,
							Name:        "token-type",
							Description: "Token to Update",
							Required:    true,
						},
						{
							Type:        discordgo.ApplicationCommandOptionNumber,
							Name:        "amount",
							Description: "Amont of tokens to add a transaction of",
							Required:    true,
						},
					},
				},
				{
					Name:        "list-tokens",
					Description: "List all tokens",
					Type:        discordgo.ApplicationCommandOptionSubCommand,
				},
				{
					Name:        "add-transaction",
					Description: "Create a transaction",
					Type:        discordgo.ApplicationCommandOptionSubCommand,
					Options: []*discordgo.ApplicationCommandOption{
						{
							Name:         "user",
							Description:  "User to change tokens of",
							Type:         discordgo.ApplicationCommandOptionUser,
							Required:     true,
							Autocomplete: true,
						},
						{
							Type:        discordgo.ApplicationCommandOptionString,
							Name:        "token-type",
							Description: "Token to Update",
							Required:    true,
						},
						{
							Type:        discordgo.ApplicationCommandOptionNumber,
							Name:        "amount",
							Description: "Amont of tokens to add a transaction of",
							Required:    true,
						},
					},
				},
			},
		},
	}

	CommandHandlers = map[string]func(s *discordgo.Session, i *discordgo.InteractionCreate){
		"kudos":     HandleKudoChatCommandGroup,
		"Give Kudo": HandleKudoAppCommandGiveKudo,
	}
)
