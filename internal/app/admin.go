package app

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/smithsps/ddbm-unified/internal/domain"
	"github.com/smithsps/ddbm-unified/internal/httpadmin"
	"github.com/smithsps/ddbm-unified/internal/ports"
	"github.com/smithsps/ddbm-unified/internal/riot"
	"github.com/smithsps/ddbm-unified/internal/store/sqlite"
)

// AdminEconomy is the httpadmin.EconomyService adapter. Every adjustment is a
// normal signed ledger entry, so an admin correction is as auditable as a bet.
type AdminEconomy struct{ Service *Service }

func (a AdminEconomy) AdjustBalance(ctx context.Context, userID string, amount int64, reason, actorID string) error {
	if userID == "" || amount == 0 {
		return errors.New("an adjustment needs a member and a non-zero amount")
	}
	now := a.Service.now()
	// The reference carries who did it, why, and when: the ledger's unique
	// (guild, reason, ref) index then lets two identical corrections coexist.
	ref := fmt.Sprintf("%s:admin:%s:%s:%d", userID, actorID, sanitizeReason(reason), now.UnixNano())
	_, err := a.Service.Store.Credit(ctx, domain.CreditRequest{
		GuildID: a.Service.GuildID, UserID: userID, Amount: amount,
		Kind: domain.EntryAdjustment, Reference: ref, RequestKey: ref, Now: now,
	})
	if errors.Is(err, sqlite.ErrInsufficientFunds) {
		return errors.New("that would put the member below zero coins")
	}
	if err != nil {
		return err
	}
	a.Service.log("admin %s adjusted %s by %d (%s)", actorID, userID, amount, sanitizeReason(reason))
	return nil
}

func sanitizeReason(reason string) string {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return "unspecified"
	}
	reason = strings.Map(func(r rune) rune {
		if r == ':' || r == '\n' || r == '\r' {
			return '-'
		}
		return r
	}, reason)
	if len(reason) > 120 {
		reason = reason[:120]
	}
	return reason
}

// AdminMarkets is the httpadmin.MarketService adapter. Recovery is the
// "the board is gone" button: it forgets the Discord message and republishes.
type AdminMarkets struct{ Service *Service }

func (a AdminMarkets) ListMarkets(ctx context.Context) ([]httpadmin.Market, error) {
	rows, err := a.Service.Store.MarketSummaries(ctx, a.Service.GuildID, 50)
	if err != nil {
		return nil, err
	}
	out := make([]httpadmin.Market, 0, len(rows))
	for _, r := range rows {
		out = append(out, httpadmin.Market{ID: r.ID, Status: r.State, UpdatedAt: r.UpdatedAt})
	}
	return out, nil
}

func (a AdminMarkets) RecoverMarket(ctx context.Context, marketID, reason, actorID string) error {
	if marketID == "" {
		return errors.New("name the market to recover")
	}
	if _, err := a.Service.Store.GetMarket(ctx, a.Service.GuildID, marketID); err != nil {
		return errors.New("no such market in this guild")
	}
	now := a.Service.now()
	if _, err := a.Service.Store.GetMarketProjection(ctx, marketID); errors.Is(err, sqlite.ErrNotFound) {
		if err := a.Service.registerBoard(ctx, marketID, now); err != nil {
			return err
		}
	} else if err != nil {
		return err
	} else if err := a.Service.Store.ResetProjection(ctx, marketID, now); err != nil {
		return err
	}
	a.Service.log("admin %s is recovering the board for market %s (%s)", actorID, marketID, sanitizeReason(reason))
	return a.Service.ProjectMarket(ctx, marketID)
}

// SchemaCheck backs /healthz.
type SchemaCheck struct{ Store Store }

func (c SchemaCheck) CheckSchema(ctx context.Context) error { return c.Store.CheckSchema(ctx) }

// Membership answers httpadmin's authoritative guild check with a live Discord
// lookup rather than the local member cache.
type Membership struct{ Discord ports.Discord }

func (m Membership) IsMember(ctx context.Context, guildID, userID string) (bool, error) {
	if _, err := m.Discord.GetGuildMember(ctx, guildID, userID); err != nil {
		if errors.Is(err, ports.ErrNotFound) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

// DiscordStatus is informational only: a Discord problem must not fail a
// health check that the database passes.
type DiscordStatus struct {
	Discord   ports.Discord
	GuildID   string
	BotUserID string
	Gateway   bool
}

func (d DiscordStatus) DiscordStatus(ctx context.Context) (string, error) {
	if !d.Gateway {
		return "gateway disabled", nil
	}
	if d.BotUserID == "" {
		return "ok", nil
	}
	if _, err := d.Discord.GetGuildMember(ctx, d.GuildID, d.BotUserID); err != nil {
		return "unavailable", nil
	}
	return "ok", nil
}

// AdminRiot is the httpadmin.RiotService adapter. Linking resolves the Riot ID
// through the Riot API so a typo becomes an error at link time rather than an
// account that is never found in a game.
type AdminRiot struct {
	Service *Service
	API     riot.API
}

func (a AdminRiot) ListAccounts(ctx context.Context) ([]httpadmin.RiotAccount, error) {
	accounts, err := a.Service.Store.ListRiotAccounts(ctx, a.Service.GuildID)
	if err != nil {
		return nil, err
	}
	out := make([]httpadmin.RiotAccount, 0, len(accounts))
	for _, account := range accounts {
		riotID := account.GameName
		if account.TagLine != "" {
			riotID += "#" + account.TagLine
		}
		out = append(out, httpadmin.RiotAccount{
			PUUID: account.PUUID, DiscordUserID: account.DiscordUserID, DisplayName: account.DisplayName,
			RiotID: riotID, Platform: account.PlatformID, AutoWatch: account.AutoWatch,
			Status: account.SpectatorStatus, LastError: account.LastError, LastCheckedAt: account.LastCheckedAt,
		})
	}
	return out, nil
}

func (a AdminRiot) LinkAccount(ctx context.Context, discordUserID, riotID, platform, actorID string) error {
	gameName, tagLine, ok := strings.Cut(strings.TrimSpace(riotID), "#")
	if !ok || strings.TrimSpace(gameName) == "" || strings.TrimSpace(tagLine) == "" {
		return errors.New("a Riot ID looks like Name#TAG")
	}
	platform = strings.ToUpper(strings.TrimSpace(platform))
	route := riot.RegionalRoute(platform)
	if route == "" {
		return fmt.Errorf("%q is not a supported platform", platform)
	}
	if a.API == nil {
		return errors.New("the Riot API is not configured")
	}
	account, err := a.API.AccountByRiotID(ctx, gameName, tagLine, route)
	if err != nil {
		if errors.Is(err, riot.ErrNotFound) {
			return errors.New("Riot does not know that Riot ID")
		}
		return err
	}
	now := a.Service.now()
	displayName := account.GameName
	if name, err := a.Service.Store.DisplayName(ctx, a.Service.GuildID, discordUserID); err == nil && name != "" {
		displayName = name
	}
	err = a.Service.Store.UpsertRiotAccount(ctx, sqlite.RiotAccount{
		GuildID: a.Service.GuildID, DiscordUserID: discordUserID, DisplayName: displayName,
		PUUID: account.PUUID, GameName: account.GameName, TagLine: account.TagLine,
		PlatformID: platform, RegionalRoute: route, AutoWatch: true,
	}, now)
	if err != nil {
		return err
	}
	a.Service.log("admin %s linked %s (%s) to member %s", actorID, account.RiotID(), platform, discordUserID)
	return nil
}

func (a AdminRiot) SetAutoWatch(ctx context.Context, puuid string, watch bool, actorID string) error {
	a.Service.log("admin %s set auto-watch=%v for %s", actorID, watch, puuid)
	return a.Service.Store.SetRiotAutoWatch(ctx, a.Service.GuildID, puuid, watch, a.Service.now())
}

func (a AdminRiot) UnlinkAccount(ctx context.Context, puuid, actorID string) error {
	a.Service.log("admin %s unlinked %s", actorID, puuid)
	return a.Service.Store.DeleteRiotAccount(ctx, a.Service.GuildID, puuid)
}
