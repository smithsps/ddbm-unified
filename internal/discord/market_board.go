package discord

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"strings"
	"time"

	"github.com/smithsps/ddbm-unified/internal/ports"
)

const marketPrefix = "ddbm.market"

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

// Marker prefixes each component custom ID. The market ID is encoded so
// delimiters in an external ID cannot corrupt parsing.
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
type NextGameTarget struct{ UserID, Name string }

type MarketBoard struct {
	ShowAlerts     bool
	NextGame       []NextGameTarget
	Identity       MarketIdentity
	Title          string
	Description    string
	FirstLabel     string
	SecondLabel    string
	FirstStake     int64
	SecondStake    int64
	State          MarketState
	LocksAt        time.Time
	ResolvedSide   string
	BettorSummary  string
	PayoutSummary  string
	Condensed      bool
	ThumbnailURL   string
	PlayingSummary string
	LineupSummary  string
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
	if description == "" && board.State != MarketOpen {
		description = marketStatus(board)
	}
	color := marketColor(board.State)
	lines := []string{}
	if !board.Condensed {
		lines = append(lines, marketTotals(board, first, second))
	}
	if board.PlayingSummary != "" {
		lines = append(lines, "**Playing**\n"+board.PlayingSummary)
	}
	if board.LineupSummary != "" {
		lines = append(lines, board.LineupSummary)
	}
	if !board.Condensed && board.BettorSummary != "" {
		lines = append(lines, "**Bets**\n"+board.BettorSummary)
	}
	if board.PayoutSummary != "" {
		lines = append(lines, "**Payouts**\n"+board.PayoutSummary)
	}
	if board.State == MarketOpen && !board.LocksAt.IsZero() {
		lines = append(lines, fmt.Sprintf("Locks <t:%d:R>", board.LocksAt.Unix()))
	}
	message := ports.Message{
		Nonce: board.Identity.Nonce,
		V2:    &ports.ComponentsV2{AccentColor: &color, Header: marketHeader(board.Title, description), ThumbnailURL: board.ThumbnailURL, Lines: lines},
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
	for _, target := range board.NextGame {
		message.Components = append(message.Components, ports.Component{Label: "🎲 Bet on " + target.Name + "'s next game", CustomID: board.Identity.CustomID("next", target.UserID), Style: ports.ButtonPrimary})
	}
	if board.ShowAlerts {
		message.Components = append(message.Components, ports.Component{Emoji: "🔔", CustomID: board.Identity.CustomID("alerts", ""), Style: ports.ButtonSecondary})
	}
	return message
}

func marketHeader(title, description string) string {
	header := "**" + title + "**"
	if description != "" {
		header += "\n" + description
	}
	return header
}

func marketTotals(board MarketBoard, first, second string) string {
	total := board.FirstStake + board.SecondStake
	if total <= 0 {
		return fmt.Sprintf("**%s**: 0 coins\n**%s**: 0 coins", first, second)
	}
	firstPercent := board.FirstStake * 100 / total
	secondPercent := board.SecondStake * 100 / total
	return fmt.Sprintf("**%s**: %d coins (%d%%)\n**%s**: %d coins (%d%%)", first, board.FirstStake, firstPercent, second, board.SecondStake, secondPercent)
}

func marketStatus(board MarketBoard) string {
	switch board.State {
	case MarketOpen:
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

// MarketBoards centralizes create/edit behavior so callers preserve one
// message reference instead of accidentally posting duplicate market boards.
type MarketBoards struct{ Discord ports.Discord }

func (b MarketBoards) Create(ctx context.Context, channelID string, board MarketBoard) (ports.MessageRef, error) {
	return b.Discord.CreateMessage(ctx, channelID, RenderMarketBoard(board))
}

func (b MarketBoards) Edit(ctx context.Context, ref ports.MessageRef, board MarketBoard) error {
	return b.Discord.EditMessage(ctx, ref, RenderMarketBoard(board))
}
