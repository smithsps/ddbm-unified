package main

import (
	"ddbm/commands"
	"flag"
	"log"
	"os"
	"os/signal"

	"github.com/bwmarrin/discordgo"
)

var (
	GuildID  = flag.String("guild", "297601155863805953", "DDBM Guild ID")
	BotToken = flag.String("token", "REDACTED", "Bot access token")
	AppID    = flag.String("app", "625171374448705536", "Application ID")
	Cleanup  = flag.Bool("cleanup", true, "Cleanup of commands")
)

var session *discordgo.Session

func init() { flag.Parse() }

func init() {
	var err error
	session, err = discordgo.New("Bot " + *BotToken)
	if err != nil {
		log.Fatalf("Invalid bot parameters: %v", err)
	}
}

func initCommands() ([]*discordgo.ApplicationCommand, error) {
	session.AddHandler(func(session *discordgo.Session, interaction *discordgo.InteractionCreate) {
		if handler, ok := commands.CommandHandlers[interaction.ApplicationCommandData().Name]; ok {
			handler(session, interaction)
		}
	})

	createdCommands, err := session.ApplicationCommandBulkOverwrite(session.State.User.ID, *GuildID, commands.Commands)

	return createdCommands, err
}

func main() {
	session.AddHandler(func(s *discordgo.Session, r *discordgo.Ready) {
		log.Println("Bot is up!")
	})

	err := session.Open()
	if err != nil {
		log.Fatalf("Cannot open the session: %v", err)
	}
	defer session.Close()

	createdCommands, err := initCommands()

	if err != nil {
		log.Fatalf("Cannot register commands: %v", err)
	}

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt)
	<-stop
	log.Println("Graceful shutdown")

	if !*Cleanup {
		return
	}

	for _, cmd := range createdCommands {
		err := session.ApplicationCommandDelete(*AppID, *GuildID, cmd.ID)
		if err != nil {
			log.Fatalf("Cannot delete slash command %q: %v", cmd.Name, err)
		}
	}

}
