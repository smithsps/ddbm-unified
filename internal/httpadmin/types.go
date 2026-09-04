// Package httpadmin is a small, server-rendered administrative HTTP adapter.
// Domain changes are delegated to narrow interfaces; this package never talks
// to the database directly.
package httpadmin

import (
	"context"

	"github.com/smithsps/ddbm-unified/internal/app"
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

// MarketService provides only the two admin use cases supported here.
type MarketService interface {
	ListMarkets(context.Context) ([]app.MarketView, error)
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

// RiotService manages the League accounts auto-betting watches. It is
// optional: when it is nil the admin UI hides League entirely, which is what
// happens with no Riot API key.
type RiotService interface {
	ListAccounts(context.Context) ([]app.RiotAccountView, error)
	LinkAccount(ctx context.Context, discordUserID, riotID, platform, actorID string) error
	SetAutoWatch(ctx context.Context, puuid string, watch bool, actorID string) error
	UnlinkAccount(ctx context.Context, puuid, actorID string) error
}

// RoleMenuService manages self-service role menus. Like RiotService it is
// optional: a nil value hides the whole section, which is what happens when
// the process runs without a Discord gateway.
type RoleMenuService interface {
	ListMenus(context.Context) ([]app.RoleMenuView, error)
	AvailableRoles(context.Context) ([]app.GuildRoleView, error)
	CreateMenu(ctx context.Context, channelID, title, description, actorID string) (string, error)
	DeleteMenu(ctx context.Context, menuID, actorID string) error
	AddOption(ctx context.Context, menuID, roleID, label, emoji, actorID string) error
	RemoveOption(ctx context.Context, menuID string, optionID int64, actorID string) error
	PublishMenu(ctx context.Context, menuID, actorID string) error
}
