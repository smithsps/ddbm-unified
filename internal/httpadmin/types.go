// Package httpadmin is a small, server-rendered administrative HTTP adapter.
// Domain changes are delegated to narrow interfaces; this package never talks
// to the database directly.
package httpadmin

import (
	"context"
	"time"
)

// Identity is the minimal data returned by Discord's identify scope.
type Identity struct {
	ID       string
	Username string
}

// OAuthClient is deliberately independent of a particular OAuth library.
type OAuthClient interface {
	AuthorizationURL(state string) string
	Exchange(context.Context, string) (Identity, error)
}

// GuildMembership must be backed by an authoritative Discord guild lookup,
// not a stale local cache. It is checked on authentication and every admin
// request.
type GuildMembership interface {
	IsMember(ctx context.Context, guildID, userID string) (bool, error)
}

// EconomyService records an auditable administrative balance adjustment.
// Its implementation owns all business rules, transaction handling, and SQL.
type EconomyService interface {
	AdjustBalance(ctx context.Context, discordUserID string, amount int64, reason, actorID string) error
}

// Market is the small projection needed by the listing page.
type Market struct {
	ID        string
	Status    string
	UpdatedAt time.Time
}

// MarketService provides only the two admin use cases supported here.
type MarketService interface {
	ListMarkets(context.Context) ([]Market, error)
	RecoverMarket(ctx context.Context, matchID, reason, actorID string) error
}

// SchemaChecker reports whether the database is reachable and schema-ready.
// It is intentionally separate from admin domain services.
type SchemaChecker interface {
	CheckSchema(context.Context) error
}

// DiscordStatusProvider is informational only: a Discord outage must not make
// a ready database fail /healthz.
type DiscordStatusProvider interface {
	DiscordStatus(context.Context) (string, error)
}

// RiotAccount is the League link shown on the admin page.
type RiotAccount struct {
	PUUID, DiscordUserID, DisplayName string
	RiotID, Platform                  string
	AutoWatch                         bool
	Status, LastError                 string
	LastCheckedAt                     time.Time
}

// RiotService manages the League accounts auto-betting watches. It is
// optional: when it is nil the admin UI hides League entirely, which is what
// happens with no Riot API key.
type RiotService interface {
	ListAccounts(context.Context) ([]RiotAccount, error)
	LinkAccount(ctx context.Context, discordUserID, riotID, platform, actorID string) error
	SetAutoWatch(ctx context.Context, puuid string, watch bool, actorID string) error
	UnlinkAccount(ctx context.Context, puuid, actorID string) error
}

// RoleMenu is one self-service role picker as the admin page shows it.
type RoleMenu struct {
	ID, ChannelID, Title, Description string
	MessageID, Status, LastError      string
	Published                         bool
	Options                           []RoleMenuOption
}

type RoleMenuOption struct {
	ID           int64
	RoleID       string
	RoleName     string
	Label, Emoji string
}

// GuildRole is a role the bot may offer on a menu.
type GuildRole struct {
	ID, Name string
}

// RoleMenuService manages self-service role menus. Like RiotService it is
// optional: a nil value hides the whole section, which is what happens when
// the process runs without a Discord gateway.
type RoleMenuService interface {
	ListMenus(context.Context) ([]RoleMenu, error)
	AvailableRoles(context.Context) ([]GuildRole, error)
	CreateMenu(ctx context.Context, channelID, title, description, actorID string) (string, error)
	DeleteMenu(ctx context.Context, menuID, actorID string) error
	AddOption(ctx context.Context, menuID, roleID, label, emoji, actorID string) error
	RemoveOption(ctx context.Context, menuID string, optionID int64, actorID string) error
	PublishMenu(ctx context.Context, menuID, actorID string) error
}
