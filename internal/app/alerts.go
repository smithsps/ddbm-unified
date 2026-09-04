package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/smithsps/ddbm-unified/internal/domain"
	"github.com/smithsps/ddbm-unified/internal/ports"
)

// ---------------------------------------------------------- alert role ---

// alertExpiry is the next economy-day boundary: an opt-in lasts for the rest
// of the current betting day and no longer, so nobody accumulates a permanent
// ping role by accident.
func (s *Service) alertExpiry(at time.Time) time.Time {
	return domain.WindowStart(at, s.Store.ResetHour(), false).AddDate(0, 0, 1)
}

// alerts answers /bet alerts on|off. The Discord role is applied immediately
// when possible; if that call fails the subscription still stands and the
// reconciliation pass grants the role later.
func (s *Service) alerts(ctx context.Context, in ports.Interaction) error {
	if s.AlertRoleID == "" {
		return s.reply(ctx, in, "Betting alerts are not configured on this server.")
	}
	now := s.now()
	switch strings.ToLower(in.Options["state"]) {
	case "off":
		removed, err := s.Store.DisableBettingAlert(ctx, s.GuildID, in.User.ID)
		if err != nil {
			return s.fail(ctx, in, "turn off betting alerts", err)
		}
		if !removed {
			return s.reply(ctx, in, "You were not signed up for betting alerts.")
		}
		if err := s.Discord.RemoveGuildMemberRole(ctx, s.GuildID, in.User.ID, s.AlertRoleID); err != nil {
			s.log("could not remove alert role from %s: %v", in.User.ID, err)
		}
		return s.reply(ctx, in, "Betting alerts off.")
	default:
		expires := s.alertExpiry(now)
		if err := s.Store.EnableBettingAlert(ctx, s.GuildID, in.User.ID, expires, now); err != nil {
			return s.fail(ctx, in, "turn on betting alerts", err)
		}
		if err := s.Discord.AddGuildMemberRole(ctx, s.GuildID, in.User.ID, s.AlertRoleID); err != nil {
			s.log("could not grant alert role to %s: %v", in.User.ID, err)
			return s.reply(ctx, in, "Betting alerts on until %s — the role will follow shortly.", expires.UTC().Format(time.RFC822))
		}
		if err := s.Store.MarkAlertRoleApplied(ctx, s.GuildID, in.User.ID, true, now); err != nil {
			s.log("could not record alert role for %s: %v", in.User.ID, err)
		}
		return s.reply(ctx, in, "Betting alerts on until %s.", expires.UTC().Format(time.RFC822))
	}
}

// reconcileAlerts grants the role to anyone still missing it and takes it back
// from lapsed subscribers. A subscription row is deleted only after its role
// has actually been removed, so a Discord outage cannot strand the role.
func (s *Service) reconcileAlerts(ctx context.Context) error {
	if s.AlertRoleID == "" {
		return nil
	}
	now := s.now()
	var failures error
	active, err := s.Store.ActiveAlerts(ctx, s.GuildID, now)
	if err != nil {
		return fmt.Errorf("list betting alert subscribers: %w", err)
	}
	for _, alert := range active {
		if alert.RoleApplied {
			continue
		}
		if err := s.Discord.AddGuildMemberRole(ctx, s.GuildID, alert.UserID, s.AlertRoleID); err != nil {
			failures = errors.Join(failures, fmt.Errorf("grant alert role to %s: %w", alert.UserID, err))
			continue
		}
		if err := s.Store.MarkAlertRoleApplied(ctx, s.GuildID, alert.UserID, true, now); err != nil {
			failures = errors.Join(failures, err)
		}
	}
	expired, err := s.Store.ExpiredAlerts(ctx, s.GuildID, now)
	if err != nil {
		return errors.Join(failures, fmt.Errorf("list expired betting alerts: %w", err))
	}
	for _, alert := range expired {
		if alert.RoleApplied {
			if err := s.Discord.RemoveGuildMemberRole(ctx, s.GuildID, alert.UserID, s.AlertRoleID); err != nil && !errors.Is(err, ports.ErrNotFound) {
				failures = errors.Join(failures, fmt.Errorf("revoke alert role from %s: %w", alert.UserID, err))
				continue
			}
		}
		if _, err := s.Store.DisableBettingAlert(ctx, s.GuildID, alert.UserID); err != nil {
			failures = errors.Join(failures, err)
		}
	}
	return failures
}

// announceMarket pings the alert role once, when a market's board is first
// posted. It is deliberately a separate message: the board is edited many
// times, and an edit must never re-notify anyone.
func (s *Service) announceMarket(ctx context.Context, title string) {
	if s.AlertRoleID == "" || s.MarketChannelID == "" {
		return
	}
	subscribed, err := s.Store.ActiveAlerts(ctx, s.GuildID, s.now())
	if err != nil || len(subscribed) == 0 {
		return
	}
	content := fmt.Sprintf("<@&%s> new market: **%s**", s.AlertRoleID, title)
	if _, err := s.Discord.CreateMessage(ctx, s.MarketChannelID, ports.Message{Content: content}); err != nil {
		s.log("could not announce market %q: %v", title, err)
	}
}
