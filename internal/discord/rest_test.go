package discord

import (
	"testing"

	"github.com/bwmarrin/discordgo"
	"github.com/smithsps/ddbm-unified/internal/ports"
)

func TestDiscordComponentsV2BuildsOneGroupedContainer(t *testing.T) {
	color := 42
	components := discordComponentsV2(&ports.ComponentsV2{AccentColor: &color, Header: "header", ThumbnailURL: "https://example.test/icon.png", Lines: []string{"line"}}, []ports.Component{{Label: "Bet", CustomID: "bet", Style: ports.ButtonSuccess}})
	if len(components) != 1 {
		t.Fatalf("components = %#v", components)
	}
	container, ok := components[0].(discordgo.Container)
	if !ok {
		t.Fatalf("component = %T, want Container", components[0])
	}
	section, ok := container.Components[0].(discordgo.Section)
	if !ok {
		t.Fatalf("header = %T, want Section", container.Components[0])
	}
	if thumbnail, ok := section.Accessory.(discordgo.Thumbnail); !ok || thumbnail.Media.URL != "https://example.test/icon.png" {
		t.Fatalf("accessory = %#v", section.Accessory)
	}
	if _, ok := container.Components[len(container.Components)-1].(discordgo.ActionsRow); !ok {
		t.Fatalf("buttons = %T, want ActionsRow", container.Components[len(container.Components)-1])
	}
	withoutThumbnail := discordComponentsV2(&ports.ComponentsV2{Header: "header"}, nil)
	bare := withoutThumbnail[0].(discordgo.Container).Components[0]
	if _, ok := bare.(discordgo.TextDisplay); !ok {
		t.Fatalf("bare header = %T, want TextDisplay", bare)
	}
}
