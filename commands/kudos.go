package commands

import (
	"github.com/bwmarrin/discordgo"
	//"database/sql"

	_ "modernc.org/sqlite"
)

func HandleKudoChatCommandGroup(s *discordgo.Session, i *discordgo.InteractionCreate) {
	options := i.ApplicationCommandData().Options

	switch options[0].Name {
	case "give":
		giveKudo(s, i)
	case "check":
		checkKudo(s, i)
	}
}

func HandleKudoAppCommandGiveKudo(s *discordgo.Session, i *discordgo.InteractionCreate) {
	giveKudo(s, i)
}

func giveKudo(s *discordgo.Session, i *discordgo.InteractionCreate) {

	s.InteractionRespond(i.Interaction, &discordgo.InteractionResponse{
		Type: discordgo.InteractionResponseChannelMessageWithSource,
		Data: &discordgo.InteractionResponseData{
			Content: "You gave a kudo!",
			Flags:   discordgo.MessageFlagsEphemeral,
		},
	})
}

func checkKudo(s *discordgo.Session, i *discordgo.InteractionCreate) {
	s.InteractionRespond(i.Interaction, &discordgo.InteractionResponse{
		Type: discordgo.InteractionResponseChannelMessageWithSource,
		Data: &discordgo.InteractionResponseData{
			Content: "You have 0 kudos.",
			Flags:   discordgo.MessageFlagsEphemeral,
		},
	})
}
