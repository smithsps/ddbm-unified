package discord

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/smithsps/ddbm-unified/internal/ports"
)

type BetSlip struct {
	Identity                     MarketIdentity
	MarketTitle, Side, SideLabel string
	Balance, Stake, PaysAbout    int64
	MaxBet                       int64
	Notice                       string
	Blocked                      bool
}

func RenderBetSlip(b BetSlip) ports.Message {
	if b.Blocked {
		return ports.Message{Content: b.Notice}
	}
	lines := []string{}
	if b.Notice != "" {
		lines = append(lines, b.Notice)
	}
	lines = append(lines, fmt.Sprintf("**Bet on %s** · %s", b.SideLabel, b.MarketTitle))
	stake := "No bet yet"
	if b.Stake > 0 {
		stake = fmt.Sprintf("You have **%d** on %s", b.Stake, b.SideLabel)
	}
	lines = append(lines, fmt.Sprintf("Balance **%d** · %s", b.Balance, stake))
	if b.Stake > 0 {
		lines = append(lines, fmt.Sprintf("Your %d pays about **+%d** if %s holds", b.Stake, b.PaysAbout, b.SideLabel))
	}
	m := ports.Message{Content: strings.Join(lines, "\n")}
	style := ports.ButtonSuccess
	if b.Side == "lose" {
		style = ports.ButtonDanger
	}
	for _, amount := range []int64{25, 50, 100} {
		label := strconv.FormatInt(amount, 10)
		if b.Stake > 0 {
			label = "+" + label
		}
		m.Components = append(m.Components, ports.Component{Label: label, Style: style, CustomID: b.Identity.CustomID("quick", b.Side+":"+strconv.FormatInt(amount, 10)), Disabled: amount > b.Balance})
	}
	m.Components = append(m.Components,
		ports.Component{Label: fmt.Sprintf("Max bet (%d)", b.MaxBet), Style: style, CustomID: b.Identity.CustomID("quick", b.Side+":max"), Disabled: b.MaxBet <= 0},
		ports.Component{Label: "Custom…", Style: ports.ButtonSecondary, CustomID: b.Identity.CustomID("custom", b.Side)})
	if b.Balance < 25 {
		m.Components = append(m.Components, ports.Component{Label: "Claim daily", Emoji: "🎁", Style: ports.ButtonPrimary, CustomID: b.Identity.CustomID("daily", b.Side)})
	}
	return m
}
