package discord

import (
	"testing"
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
