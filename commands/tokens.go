package commands

import (
	"github.com/bwmarrin/discordgo"

	_ "modernc.org/sqlite"
)

func HandleTokenChatCommandGroup(s *discordgo.Session, i *discordgo.InteractionCreate) {
	options := i.ApplicationCommandData().Options

	switch options[0].Name {
	case "create-token":
		createToken(s, i)
	case "list-tokens":
		listTokens(s, i)
	case "add-transaction":
		addTransaction(s, i)
	}
}

func createToken(s *discordgo.Session, i *discordgo.InteractionCreate) {

	s.InteractionRespond(i.Interaction, &discordgo.InteractionResponse{
		Type: discordgo.InteractionResponseChannelMessageWithSource,
		Data: &discordgo.InteractionResponseData{
			Content: "Unimplemented.",
			Flags:   discordgo.MessageFlagsEphemeral,
		},
	})
}

func listTokens(s *discordgo.Session, i *discordgo.InteractionCreate) {

	s.InteractionRespond(i.Interaction, &discordgo.InteractionResponse{
		Type: discordgo.InteractionResponseChannelMessageWithSource,
		Data: &discordgo.InteractionResponseData{
			Content: "Unimplemented.",
			Flags:   discordgo.MessageFlagsEphemeral,
		},
	})
}

func addTransaction(s *discordgo.Session, i *discordgo.InteractionCreate) {

	s.InteractionRespond(i.Interaction, &discordgo.InteractionResponse{
		Type: discordgo.InteractionResponseChannelMessageWithSource,
		Data: &discordgo.InteractionResponseData{
			Content: "Unimplemented.",
			Flags:   discordgo.MessageFlagsEphemeral,
		},
	})
}
