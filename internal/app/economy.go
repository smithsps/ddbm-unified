package app

import (
	"context"
	"time"

	"github.com/smithsps/ddbm-unified/internal/domain"
	"github.com/smithsps/ddbm-unified/internal/ports"
)

// --------------------------------------------------------------- economy ---

// ensureWelcome grants the starting balance the first time a member touches
// the economy. Its request key is stable, so it can only ever pay out once.
func (s *Service) ensureWelcome(ctx context.Context, userID string) error {
	_, _, err := s.Store.ClaimGrant(ctx, domain.GrantRequest{
		GuildID: s.GuildID, UserID: userID, Kind: domain.GrantWelcome,
		RequestKey: "welcome:" + s.GuildID + ":" + userID, Now: s.now(),
	})
	return err
}

func (s *Service) balance(ctx context.Context, in ports.Interaction) error {
	if err := s.ensureWelcome(ctx, in.User.ID); err != nil {
		return s.fail(ctx, in, "open your account", err)
	}
	coins, err := s.Store.Balance(ctx, s.GuildID, in.User.ID)
	if err != nil {
		return s.fail(ctx, in, "read your balance", err)
	}
	return s.reply(ctx, in, "You have **%d** coins.", coins)
}

func (s *Service) daily(ctx context.Context, in ports.Interaction) error {
	if err := s.ensureWelcome(ctx, in.User.ID); err != nil {
		return s.fail(ctx, in, "open your account", err)
	}
	now := s.now()
	_, claimed, err := s.Store.ClaimGrant(ctx, domain.GrantRequest{
		GuildID: s.GuildID, UserID: in.User.ID, Kind: domain.GrantDaily,
		RequestKey: "daily:" + in.ID, Now: now,
	})
	if err != nil {
		return s.fail(ctx, in, "claim your daily coins", err)
	}
	coins, err := s.Store.Balance(ctx, s.GuildID, in.User.ID)
	if err != nil {
		return s.fail(ctx, in, "read your balance", err)
	}
	if !claimed {
		// The store is the authority on the turnover hour, so the hint it
		// gives can never drift from the window the claim actually used.
		next := domain.WindowStart(now, s.Store.ResetHour(), false).Add(24 * time.Hour)
		return s.reply(ctx, in, "Already claimed today. Next claim <t:%d:R>. Balance: **%d** coins.", next.Unix(), coins)
	}
	return s.reply(ctx, in, "Claimed **+%d** coins. Balance: **%d** coins.", domain.Daily50Amount, coins)
}
