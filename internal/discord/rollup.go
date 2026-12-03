package discord

import (
	"fmt"
	"strings"

	"github.com/smithsps/ddbm-unified/internal/ports"
)

type DailyRollup struct {
	Nonce, DayLabel string
	Part            int
	Entries         []string
	Markets         int
	Staked          int64
}

func RenderDailyRollup(r DailyRollup) ports.Message {
	header := "📅 **" + r.DayLabel + "** games"
	if r.Part > 1 {
		header += fmt.Sprintf(" (part %d)", r.Part)
	}
	// A busy day can have more entries than Discord permits TextDisplay blocks.
	// Join their lines into one block; the store keeps their total below 3500 characters.
	lines := []string{}
	if len(r.Entries) > 0 {
		lines = append(lines, strings.Join(r.Entries, "\n\n"))
	}
	lines = append(lines, fmt.Sprintf("-# %d markets · %d coins bet", r.Markets, r.Staked))
	color := 0x5865F2
	return ports.Message{Nonce: r.Nonce, V2: &ports.ComponentsV2{AccentColor: &color, Header: header, Lines: lines}}
}
