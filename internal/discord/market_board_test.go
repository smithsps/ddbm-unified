package discord

import (
	"strings"
	"testing"
	"time"
)

func TestMarketCustomIDRoundTrip(t *testing.T) {
	id := MarketIdentity{MarketID: "market:with delimiters", Nonce: "stored-nonce"}
	customID := id.CustomID("side", "win")
	if customID == "" {
		t.Fatal("custom ID unexpectedly rejected")
	}
	action, ok := ParseMarketCustomID(customID)
	if !ok {
		t.Fatal("custom ID did not parse")
	}
	if action.Identity != id || action.Action != "side" || action.Value != "win" {
		t.Fatalf("parsed action = %#v", action)
	}
}

func TestRenderMarketBoardUsesV2ChampionBlocksOnlyWhenPresent(t *testing.T) {
	board := MarketBoard{Identity: MarketIdentity{MarketID: "42", Nonce: "nonce"}, Title: "League", FirstStake: 10, SecondStake: 20, State: MarketOpen, ThumbnailURL: "https://example.test/icon.png", PlayingSummary: "Player — Wukong", LineupSummary: "**Allies**: Wukong\n**Enemies**: Annie", BettorSummary: "Player: 10"}
	message := RenderMarketBoard(board)
	if message.V2 == nil || len(message.Embeds) != 0 || message.Content != "" {
		t.Fatalf("message = %#v", message)
	}
	if message.V2.ThumbnailURL != board.ThumbnailURL {
		t.Fatalf("thumbnail = %q", message.V2.ThumbnailURL)
	}
	joined := strings.Join(message.V2.Lines, "\n")
	for _, want := range []string{"**Playing**", "**Allies**", "**Bets**"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("lines %q missing %q", joined, want)
		}
	}
	empty := RenderMarketBoard(MarketBoard{Identity: board.Identity, Title: board.Title, State: MarketOpen})
	joined = strings.Join(empty.V2.Lines, "\n")
	for _, unwanted := range []string{"**Playing**", "**Allies**", "**Bets**"} {
		if strings.Contains(joined, unwanted) {
			t.Fatalf("lines %q unexpectedly contain %q", joined, unwanted)
		}
	}
	settledEmpty := RenderMarketBoard(MarketBoard{Identity: board.Identity, Title: board.Title, State: MarketLocked, Condensed: true, BettorSummary: "No bets yet"})
	joined = strings.Join(settledEmpty.V2.Lines, "\n")
	for _, unwanted := range []string{"coins", "**Bets**", "No bets yet"} {
		if strings.Contains(joined, unwanted) {
			t.Fatalf("condensed lines %q unexpectedly contain %q", joined, unwanted)
		}
	}
}

func TestRenderMarketBoardShowsPercentagesAndPayouts(t *testing.T) {
	board := MarketBoard{Identity: MarketIdentity{MarketID: "42", Nonce: "nonce"}, Title: "League", FirstLabel: "Win", SecondLabel: "Loss", FirstStake: 60, SecondStake: 40, State: MarketResolved, BettorSummary: "Win: Alice (60)\nLoss: Bob (40)", PayoutSummary: "Alice (100)"}
	joined := strings.Join(RenderMarketBoard(board).V2.Lines, "\n")
	for _, want := range []string{"Win**: 60 coins (60%)", "Loss**: 40 coins (40%)", "**Bets**", "**Payouts**\nAlice (100)"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("lines %q missing %q", joined, want)
		}
	}
}

func TestRenderMarketBoardPutsOpenLockCountdownLast(t *testing.T) {
	locksAt := time.Unix(1_800_000_000, 0)
	board := MarketBoard{Identity: MarketIdentity{MarketID: "42", Nonce: "nonce"}, Title: "League", State: MarketOpen, LocksAt: locksAt}
	message := RenderMarketBoard(board)
	if strings.Contains(message.V2.Header, "Locks") {
		t.Fatalf("header includes lock countdown: %q", message.V2.Header)
	}
	if got, want := message.V2.Lines[len(message.V2.Lines)-1], "Locks <t:1800000000:R>"; got != want {
		t.Fatalf("last line = %q, want %q", got, want)
	}
}

func TestRenderMarketBoardIsStableAndIdentifiesItsButtons(t *testing.T) {
	board := MarketBoard{
		Identity: MarketIdentity{MarketID: "42", Nonce: "the-persisted-nonce"},
		Title:    "Will blue team win?", FirstLabel: "Blue", SecondLabel: "Red",
		FirstStake: 25, SecondStake: 10, State: MarketOpen,
	}
	first, second := RenderMarketBoard(board), RenderMarketBoard(board)
	if first.Nonce != board.Identity.Nonce {
		t.Fatalf("nonce = %q", first.Nonce)
	}
	if len(first.Components) != 2 || first.Components[0].CustomID != second.Components[0].CustomID {
		t.Fatalf("render must be deterministic: %#v != %#v", first.Components, second.Components)
	}
	action, ok := ParseMarketCustomID(first.Components[0].CustomID)
	if !ok || action.Identity != board.Identity || action.Action != "side" || action.Value != "win" {
		t.Fatalf("first button does not identify its market: %#v", action)
	}
}
