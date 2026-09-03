package discord

import (
	"testing"

	"github.com/smithsps/ddbm-unified/internal/ports"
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

func TestRenderMarketBoardIsStableAndMarked(t *testing.T) {
	board := MarketBoard{
		Identity: MarketIdentity{MarketID: "42", Nonce: "the-persisted-nonce"},
		Title:    "Will blue team win?", FirstLabel: "Blue", SecondLabel: "Red",
		FirstStake: 25, SecondStake: 10, State: MarketOpen,
	}
	first, second := RenderMarketBoard(board), RenderMarketBoard(board)
	if first.Marker != board.Identity.Marker() || first.Nonce != board.Identity.Nonce {
		t.Fatalf("marker/nonce = %q/%q", first.Marker, first.Nonce)
	}
	if len(first.Embeds) != 1 || first.Embeds[0].Footer != board.Identity.Marker() {
		t.Fatalf("rendered board has no discoverable marker: %#v", first.Embeds)
	}
	if len(first.Components) != 2 || first.Components[0].CustomID != second.Components[0].CustomID {
		t.Fatalf("render must be deterministic: %#v != %#v", first.Components, second.Components)
	}
	action, ok := ParseMarketCustomID(first.Components[0].CustomID)
	if !ok || action.Identity != board.Identity || action.Action != "side" || action.Value != "win" {
		t.Fatalf("first button does not identify its market: %#v", action)
	}
}

func TestAdoptRequiresMatchingMarker(t *testing.T) {
	id := MarketIdentity{MarketID: "42", Nonce: "nonce"}
	fake := &memoryDiscord{message: ports.Message{Embeds: []ports.Embed{{Footer: id.Marker()}}, Marker: id.Marker()}}
	boards := MarketBoards{Discord: fake}
	ref := ports.MessageRef{ChannelID: "channel", MessageID: "message"}
	if _, err := boards.Adopt(t.Context(), ref, id); err != nil {
		t.Fatalf("adopt matching board: %v", err)
	}
	if _, err := boards.Adopt(t.Context(), ref, MarketIdentity{MarketID: "different", Nonce: "nonce"}); err != ErrMarketBoardNotFound {
		t.Fatalf("adopt unrelated board error = %v", err)
	}
}
