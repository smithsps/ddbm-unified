package discord

import (
	"encoding/json"
	"github.com/smithsps/ddbm-unified/internal/ports"
	"strings"
	"testing"
)

func TestBoardShowsAlertButtonOnlyWhenAlertsAreConfigured(t *testing.T) {
	for _, state := range []MarketState{MarketOpen, MarketLocked, MarketPending, MarketResolved, MarketCanceled} {
		b := MarketBoard{Identity: MarketIdentity{MarketID: "one", Nonce: "nonce"}, State: state}
		plain := RenderMarketBoard(b)
		b.ShowAlerts = true
		alert := RenderMarketBoard(b)
		if len(alert.Components) != len(plain.Components)+1 {
			t.Fatal(state)
		}
		button := alert.Components[len(alert.Components)-1]
		if button.Label != "" || button.Emoji != "🔔" {
			t.Fatal(button)
		}
		encoded, err := json.Marshal(discordComponents([]ports.Component{button}))
		if err != nil || strings.Contains(string(encoded), "\"label\":\"\"") {
			t.Fatalf("%s %v", encoded, err)
		}
	}
}

func TestBetSlipDisablesAmountsAboveTheBalance(t *testing.T) {
	m := RenderBetSlip(BetSlip{Identity: MarketIdentity{MarketID: "one", Nonce: "nonce"}, Side: "win", Balance: 50})
	if m.Components[0].Disabled || m.Components[1].Disabled || !m.Components[2].Disabled {
		t.Fatal(m.Components)
	}
}
func TestBetSlipDisablesMaxBetAtTheMatchCap(t *testing.T) {
	m := RenderBetSlip(BetSlip{Identity: MarketIdentity{MarketID: "one", Nonce: "nonce"}, Side: "win", Balance: 400, Stake: 1000})
	if b := m.Components[3]; b.Label != "Max bet (0)" || !b.Disabled {
		t.Fatal(b)
	}
	m = RenderBetSlip(BetSlip{Identity: MarketIdentity{MarketID: "one", Nonce: "nonce"}, Side: "win", Balance: 400, Stake: 700, MaxBet: 300})
	if b := m.Components[3]; b.Label != "Max bet (300)" || b.Disabled {
		t.Fatal(b)
	}
}
func TestBetSlipOffersDailyClaimWhenBalanceIsBelowTheSmallestAmount(t *testing.T) {
	for _, balance := range []int64{0, 24, 25} {
		m := RenderBetSlip(BetSlip{Identity: MarketIdentity{MarketID: "one", Nonce: "nonce"}, Side: "lose", Balance: balance})
		want := 5
		if balance < 25 {
			want = 6
		}
		if len(m.Components) != want {
			t.Fatal(m.Components)
		}
	}
}
func TestBetSlipCustomIDsFitDiscordsLimit(t *testing.T) {
	m := RenderBetSlip(BetSlip{Identity: MarketIdentity{MarketID: "next-1234567890123456789", Nonce: "1234567890123456"}, Side: "lose"})
	for _, b := range m.Components {
		if b.CustomID == "" || len(b.CustomID) > 100 {
			t.Fatal(b)
		}
	}
}
func TestBlockedBetSlipHasNoButtons(t *testing.T) {
	m := RenderBetSlip(BetSlip{Blocked: true, Notice: "Closed."})
	if len(m.Components) != 0 || m.Content != "Closed." {
		t.Fatal(m)
	}
}
func TestSlipActionsUseTheCorrectAcknowledgement(t *testing.T) {
	id := MarketIdentity{MarketID: "one", Nonce: "nonce"}
	for _, action := range []string{"side", "quick", "daily"} {
		r := immediateResponse(ports.Interaction{Kind: ports.InteractionComponent, CustomID: id.CustomID(action, "win")})
		want := ports.ResponseDeferUpdate
		if action == "side" {
			want = ports.ResponseDefer
		}
		if r.Kind != want || (action == "side" && !r.Ephemeral) {
			t.Fatal(r)
		}
	}
}

func TestLiveLeagueBoardOffersANextGameButtonPerSubject(t *testing.T) {
	b := MarketBoard{Identity: MarketIdentity{MarketID: "live", Nonce: "nonce"}, State: MarketLocked, NextGame: []NextGameTarget{{UserID: "alice", Name: "Alice"}, {UserID: "bob", Name: "Bob"}}, ShowAlerts: true}
	m := RenderMarketBoard(b)
	if len(m.Components) != 3 {
		t.Fatal(m)
	}
	for i, name := range []string{"Alice", "Bob"} {
		if m.Components[i].Label != "🎲 Bet on "+name+"'s next game" {
			t.Fatal(m.Components)
		}
		a, ok := ParseMarketCustomID(m.Components[i].CustomID)
		if !ok || a.Action != "next" || a.Value != b.NextGame[i].UserID {
			t.Fatal(a, ok)
		}
	}
	if m.Components[2].Emoji != "🔔" {
		t.Fatal(m.Components)
	}
}

func TestDailyRollupSeparatesGamesWithABlankLine(t *testing.T) {
	m := RenderDailyRollup(DailyRollup{Nonce: "nonce", DayLabel: "Saturday 15 Nov", Part: 1, Entries: []string{"✅ one", "❌ two"}, Markets: 2})
	if m.V2.Lines[0] != "✅ one\n\n❌ two" {
		t.Fatalf("%q", m.V2.Lines[0])
	}
}
func TestDailyRollupKeepsBusyDaysWithinTheComponentLimit(t *testing.T) {
	entries := make([]string, 60)
	for i := range entries {
		entries[i] = "✅ Game finished"
	}
	m := RenderDailyRollup(DailyRollup{Nonce: "nonce", DayLabel: "Saturday 15 Nov", Part: 2, Entries: entries, Markets: 60, Staked: 600})
	if !strings.Contains(m.V2.Header, "(part 2)") || len(m.V2.Lines) > 2 || strings.Count(m.V2.Lines[0], "Game finished") != 60 || len(m.Components) != 0 {
		t.Fatal(m)
	}
}
