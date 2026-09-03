package discord

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/smithsps/ddbm-unified/internal/ports"
)

const marketPrefix = "ddbm.market"

var ErrMarketBoardNotFound = errors.New("discord: message is not the requested market board")

// MarketIdentity is stored with a market. Nonce is generated once when the
// market is created, never while rendering. It prevents a stale button from a
// deleted/recreated market being interpreted as a current market action.
type MarketIdentity struct {
	MarketID string
	Nonce    string
}

// NewMarketNonce returns a URL-safe, opaque nonce suitable for persistent
// storage with a market. RenderMarketBoard is otherwise pure.
func NewMarketNonce() (string, error) {
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("generate market nonce: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// Marker is embedded in the board footer and prefixes each component custom
// ID. The market ID is encoded so delimiters in an external ID cannot corrupt
// parsing.
func (id MarketIdentity) Marker() string {
	return strings.Join([]string{marketPrefix, encodePart(id.MarketID), id.Nonce}, "|")
}

func ParseMarketMarker(marker string) (MarketIdentity, bool) {
	parts := strings.Split(marker, "|")
	if len(parts) != 3 || parts[0] != marketPrefix || parts[1] == "" || parts[2] == "" {
		return MarketIdentity{}, false
	}
	marketID, ok := decodePart(parts[1])
	if !ok || marketID == "" {
		return MarketIdentity{}, false
	}
	return MarketIdentity{MarketID: marketID, Nonce: parts[2]}, true
}

// CustomID creates a Discord component/modal ID bound to this exact market
// revision. action and value are application-defined; examples are side/win
// and place/win. It returns an empty string when the 100-character Discord
// limit would be exceeded, making invalid board data conspicuous before a REST
// request is made.
func (id MarketIdentity) CustomID(action, value string) string {
	if action == "" || strings.Contains(action, "|") {
		return ""
	}
	customID := id.Marker() + "|" + action
	if value != "" {
		customID += "|" + encodePart(value)
	}
	if len(customID) > 100 {
		return ""
	}
	return customID
}

type MarketAction struct {
	Identity MarketIdentity
	Action   string
	Value    string
}

func ParseMarketCustomID(customID string) (MarketAction, bool) {
	parts := strings.Split(customID, "|")
	if len(parts) != 4 && len(parts) != 5 {
		return MarketAction{}, false
	}
	id, ok := ParseMarketMarker(strings.Join(parts[:3], "|"))
	if !ok || parts[3] == "" {
		return MarketAction{}, false
	}
	action := MarketAction{Identity: id, Action: parts[3]}
	if len(parts) == 5 {
		value, ok := decodePart(parts[4])
		if !ok {
			return MarketAction{}, false
		}
		action.Value = value
	}
	return action, true
}

func encodePart(value string) string { return base64.RawURLEncoding.EncodeToString([]byte(value)) }

func decodePart(value string) (string, bool) {
	decoded, err := base64.RawURLEncoding.DecodeString(value)
	return string(decoded), err == nil
}

type MarketState string

const (
	MarketOpen     MarketState = "open"
	MarketLocked   MarketState = "locked"
	MarketResolved MarketState = "resolved"
	MarketCanceled MarketState = "canceled"
	MarketPending  MarketState = "pending_confirmation"
)

// MarketBoard is a read model supplied by application code. It does not
// contain persistence behavior, and RenderMarketBoard has no side effects.
type MarketBoard struct {
	Identity      MarketIdentity
	Title         string
	Description   string
	FirstLabel    string
	SecondLabel   string
	FirstStake    int64
	SecondStake   int64
	State         MarketState
	LocksAt       time.Time
	ResolvedSide  string
	BettorSummary string
}

func RenderMarketBoard(board MarketBoard) ports.Message {
	first, second := board.FirstLabel, board.SecondLabel
	if first == "" {
		first = "First option"
	}
	if second == "" {
		second = "Second option"
	}
	description := board.Description
	if description == "" {
		description = marketStatus(board)
	}
	embed := ports.Embed{
		Title:       board.Title,
		Description: description,
		Color:       marketColor(board.State),
		Fields: []ports.EmbedField{
			{Name: first, Value: fmt.Sprintf("%d coins", board.FirstStake), Inline: true},
			{Name: second, Value: fmt.Sprintf("%d coins", board.SecondStake), Inline: true},
		},
		Footer: board.Identity.Marker(),
	}
	if board.BettorSummary != "" {
		embed.Fields = append(embed.Fields, ports.EmbedField{Name: "Bets", Value: board.BettorSummary})
	}
	message := ports.Message{
		Embeds: []ports.Embed{embed},
		Marker: board.Identity.Marker(),
		Nonce:  board.Identity.Nonce,
	}
	if board.State == MarketOpen {
		firstID := board.Identity.CustomID("side", "win")
		secondID := board.Identity.CustomID("side", "lose")
		if firstID != "" && secondID != "" {
			message.Components = []ports.Component{
				{Label: "Bet " + first, CustomID: firstID, Style: ports.ButtonSuccess},
				{Label: "Bet " + second, CustomID: secondID, Style: ports.ButtonDanger},
			}
		}
	}
	if board.State == MarketPending {
		if customID := board.Identity.CustomID("confirm", ""); customID != "" {
			message.Components = []ports.Component{{Label: "Confirm outcome", CustomID: customID, Style: ports.ButtonPrimary}}
		}
	}
	return message
}

func marketStatus(board MarketBoard) string {
	switch board.State {
	case MarketOpen:
		if !board.LocksAt.IsZero() {
			return "Open until " + board.LocksAt.UTC().Format(time.RFC822)
		}
		return "Open for betting"
	case MarketLocked:
		return "Betting is locked"
	case MarketResolved:
		return "Resolved: " + board.ResolvedSide
	case MarketCanceled:
		return "Canceled — stakes refunded"
	case MarketPending:
		return "Awaiting confirmation"
	default:
		return "Market status unavailable"
	}
}

func marketColor(state MarketState) int {
	switch state {
	case MarketOpen:
		return 0x2ECC71
	case MarketLocked, MarketPending:
		return 0xF1C40F
	case MarketResolved:
		return 0x5865F2
	case MarketCanceled:
		return 0xE74C3C
	default:
		return 0x95A5A6
	}
}

// MarketBoards centralizes create/edit/adopt behavior so callers preserve one
// message reference instead of accidentally posting duplicate market boards.
type MarketBoards struct{ Discord ports.Discord }

func (b MarketBoards) Create(ctx context.Context, channelID string, board MarketBoard) (ports.MessageRef, error) {
	message := RenderMarketBoard(board)
	if !hasMarketMarker(message, board.Identity) {
		return ports.MessageRef{}, ErrMarketBoardNotFound
	}
	return b.Discord.CreateMessage(ctx, channelID, message)
}

func (b MarketBoards) Edit(ctx context.Context, ref ports.MessageRef, board MarketBoard) error {
	message := RenderMarketBoard(board)
	if !hasMarketMarker(message, board.Identity) {
		return ErrMarketBoardNotFound
	}
	return b.Discord.EditMessage(ctx, ref, message)
}

// Adopt proves that ref is a board for identity before application code stores
// or reuses it. It protects against attaching a market to an arbitrary Discord
// message after a configuration or migration mistake.
func (b MarketBoards) Adopt(ctx context.Context, ref ports.MessageRef, identity MarketIdentity) (ports.MessageRef, error) {
	message, err := b.Discord.GetMessage(ctx, ref)
	if err != nil {
		return ports.MessageRef{}, err
	}
	if hasMarketMarker(message, identity) {
		return ref, nil
	}
	return ports.MessageRef{}, ErrMarketBoardNotFound
}

func hasMarketMarker(message ports.Message, identity MarketIdentity) bool {
	if message.Marker != "" && message.Marker != identity.Marker() {
		return false
	}
	for _, embed := range message.Embeds {
		if embed.Footer == identity.Marker() {
			return true
		}
	}
	return false
}
