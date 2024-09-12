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
	}

	CommandHandlers = map[string]func(s *discordgo.Session, i *discordgo.InteractionCreate){
		"kudos":     HandleKudoChatCommandGroup,
		"Give Kudo": HandleKudoAppCommandGiveKudo,
	}
)
