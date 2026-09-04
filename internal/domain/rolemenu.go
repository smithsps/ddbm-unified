package domain

import "time"

// RoleMenu is a self-service role picker: one posted Discord message with a
// launcher button, plus the roles a member may toggle.
type RoleMenu struct {
	ID          string
	GuildID     string
	ChannelID   string
	Title       string
	Description string
	Nonce       string
	// Published records that an admin has asked for this menu to go out. The
	// reconciliation pass only repairs published menus.
	Published       bool
	MessageID       string
	Revision        int
	AppliedRevision int
	Status          string
	LastError       string
	Attempt         int
	NextRetryAt     time.Time
	Options         []RoleMenuOption
}

type RoleMenuOption struct {
	ID       int64
	MenuID   string
	RoleID   string
	Label    string
	Emoji    string
	Position int
}
