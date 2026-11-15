package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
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
	if strings.ToLower(in.Options["state"]) == "off" {
		return s.alertsOff(ctx, in)
	}
	return s.alertsOn(ctx, in)
}

func (s *Service) alertsOn(ctx context.Context, in ports.Interaction) error {
	if s.AlertRoleID == "" {
		return s.reply(ctx, in, "Betting alerts are not configured on this server.")
	}
	now := s.now()
	expires := s.alertExpiry(now)
	if err := s.Store.EnableBettingAlert(ctx, s.GuildID, in.User.ID, expires, now); err != nil {
		return err
	}
	if err := s.Discord.AddGuildMemberRole(ctx, s.GuildID, in.User.ID, s.AlertRoleID); err != nil {
		s.log("could not grant alert role to %s: %v", in.User.ID, err)
	} else if err := s.Store.MarkAlertRoleApplied(ctx, s.GuildID, in.User.ID, true, now); err != nil {
		return err
	}
	return s.reply(ctx, in, "🔔 You'll be pinged when a market opens, until the new day starts <t:%d:t>. Click again to turn it off.", expires.Unix())
}

func (s *Service) alertsOff(ctx context.Context, in ports.Interaction) error {
	if s.AlertRoleID == "" {
		return s.reply(ctx, in, "Betting alerts are not configured on this server.")
	}
	active, err := s.Store.ActiveAlerts(ctx, s.GuildID, s.now())
	if err != nil {
		return err
	}
	subscribed := false
	for _, alert := range active {
		if alert.UserID == in.User.ID {
			subscribed = true
			break
		}
	}
	if !subscribed {
		return s.reply(ctx, in, "You were not signed up for betting alerts.")
	}
	// Expiring first stops new pings while retaining role state until Discord confirms removal.
	if err := s.Store.EnableBettingAlert(ctx, s.GuildID, in.User.ID, s.now(), s.now()); err != nil {
		return err
	}
	if err := s.Discord.RemoveGuildMemberRole(ctx, s.GuildID, in.User.ID, s.AlertRoleID); err != nil && !errors.Is(err, ports.ErrNotFound) {
		s.log("could not remove alert role: %v", err)
	} else if _, err := s.Store.DisableBettingAlert(ctx, s.GuildID, in.User.ID); err != nil {
		return err
	}
	return s.reply(ctx, in, "🔕 Alerts off. You won't be pinged for new markets today.")
}

func (s *Service) toggleAlerts(ctx context.Context, in ports.Interaction) error {
	active, err := s.Store.ActiveAlerts(ctx, s.GuildID, s.now())
	if err != nil {
		return err
	}
	for _, a := range active {
		if a.UserID == in.User.ID {
			return s.alertsOff(ctx, in)
		}
	}
	return s.alertsOn(ctx, in)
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
func (s *Service) announceMarket(ctx context.Context, marketID, content string) {
	if s.AlertRoleID == "" || s.MarketChannelID == "" {
		return
	}
	subscribed, err := s.Store.ActiveAlerts(ctx, s.GuildID, s.now())
	if err != nil || len(subscribed) == 0 {
		return
	}
	content = fmt.Sprintf("<@&%s> %s", s.AlertRoleID, content)
	digest := sha256.Sum256([]byte(marketID + "\n" + content))
	ref, err := s.Discord.CreateMessage(ctx, s.MarketChannelID, ports.Message{Content: content, Nonce: hex.EncodeToString(digest[:12])})
	if err == nil {
		err = s.Store.RecordMarketPing(ctx, marketID, ref.ChannelID, ref.MessageID, s.now())
	}
	if err != nil {
		s.log("could not announce market %q: %v", marketID, err)
	}
}
