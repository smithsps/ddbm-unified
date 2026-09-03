package discord

import (
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"strings"

	"github.com/smithsps/ddbm-unified/internal/ports"
)

const roleMenuPrefix = "ddbm.roles"

// RoleMenuIdentity binds every button on a role menu to the exact menu that
// posted it. As with a market board, the nonce is generated once when the menu
// is created so a button from a deleted and recreated menu is inert.
type RoleMenuIdentity struct {
	MenuID string
	Nonce  string
}

// NewRoleMenuID returns a short, URL-safe identifier. It is deliberately short
// because it is base64-encoded into every button's custom ID, which Discord
// caps at 100 characters.
func NewRoleMenuID() (string, error) { return randomToken(6) }

func NewRoleMenuNonce() (string, error) { return randomToken(9) }

func randomToken(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("generate role menu token: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func (id RoleMenuIdentity) Marker() string {
	return strings.Join([]string{roleMenuPrefix, encodePart(id.MenuID), id.Nonce}, "|")
}

func ParseRoleMenuMarker(marker string) (RoleMenuIdentity, bool) {
	parts := strings.Split(marker, "|")
	if len(parts) != 3 || parts[0] != roleMenuPrefix || parts[1] == "" || parts[2] == "" {
		return RoleMenuIdentity{}, false
	}
	menuID, ok := decodePart(parts[1])
	if !ok || menuID == "" {
		return RoleMenuIdentity{}, false
	}
	return RoleMenuIdentity{MenuID: menuID, Nonce: parts[2]}, true
}

// CustomID returns an empty string when the result would exceed Discord's
// limit, so an over-long role ID fails visibly here instead of at the API.
func (id RoleMenuIdentity) CustomID(action, value string) string {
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

type RoleMenuAction struct {
	Identity RoleMenuIdentity
	Action   string
	Value    string
}

func ParseRoleMenuCustomID(customID string) (RoleMenuAction, bool) {
	parts := strings.Split(customID, "|")
	if len(parts) != 4 && len(parts) != 5 {
		return RoleMenuAction{}, false
	}
	id, ok := ParseRoleMenuMarker(strings.Join(parts[:3], "|"))
	if !ok || parts[3] == "" {
		return RoleMenuAction{}, false
	}
	action := RoleMenuAction{Identity: id, Action: parts[3]}
	if len(parts) == 5 {
		value, ok := decodePart(parts[4])
		if !ok {
			return RoleMenuAction{}, false
		}
		action.Value = value
	}
	return action, true
}

// RoleMenuBoard is the read model for the public message. It carries no
// per-member state: the message is the same for everyone, and the actual
// picking happens in a private panel.
type RoleMenuBoard struct {
	Identity    RoleMenuIdentity
	Title       string
	Description string
	Options     []RoleMenuEntry
}

type RoleMenuEntry struct {
	RoleID string
	Label  string
	Emoji  string
	// Held is only meaningful when rendering a member's private panel.
	Held bool
}

// RenderRoleMenuBoard builds the public message. A menu with no options still
// renders, so an admin can post it before finishing the role list.
func RenderRoleMenuBoard(board RoleMenuBoard) ports.Message {
	description := board.Description
	if description == "" {
		description = "Pick the roles you want. Only you can see your choices."
	}
	embed := ports.Embed{
		Title:       board.Title,
		Description: description,
		Color:       0x5865F2,
		Footer:      board.Identity.Marker(),
	}
	if len(board.Options) > 0 {
		embed.Fields = []ports.EmbedField{{Name: "Available roles", Value: roleList(board.Options)}}
	}
	message := ports.Message{
		Embeds: []ports.Embed{embed},
		Marker: board.Identity.Marker(),
		Nonce:  board.Identity.Nonce,
	}
	if customID := board.Identity.CustomID("open", ""); customID != "" {
		message.Components = []ports.Component{{Label: "Pick your roles", CustomID: customID, Style: ports.ButtonPrimary}}
	}
	return message
}

// RenderRolePanel builds the private, per-member panel. A held role gets a
// green button, so the panel doubles as the answer to "which do I have?".
func RenderRolePanel(board RoleMenuBoard) ports.Message {
	if len(board.Options) == 0 {
		return ports.Message{Content: "This menu has no roles yet."}
	}
	message := ports.Message{Content: "**" + board.Title + "** — tap a role to add or remove it."}
	for _, option := range board.Options {
		style := ports.ButtonSecondary
		if option.Held {
			style = ports.ButtonSuccess
		}
		customID := board.Identity.CustomID("toggle", option.RoleID)
		if customID == "" {
			continue
		}
		message.Components = append(message.Components, ports.Component{
			Label: option.Label, CustomID: customID, Style: style, Emoji: option.Emoji,
		})
	}
	return message
}

func roleList(options []RoleMenuEntry) string {
	lines := make([]string, 0, len(options))
	for _, option := range options {
		if option.Emoji != "" {
			lines = append(lines, option.Emoji+" "+option.Label)
		} else {
			lines = append(lines, option.Label)
		}
	}
	return strings.Join(lines, "\n")
}

func HasRoleMenuMarker(message ports.Message, identity RoleMenuIdentity) bool {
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
