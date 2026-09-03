package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/smithsps/ddbm-unified/internal/domain"
	"github.com/smithsps/ddbm-unified/internal/ports"
	"github.com/smithsps/ddbm-unified/internal/store/sqlite"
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

// -------------------------------------------------------- record roles ---

// RecalculateRecords recomputes the three betting records and moves their
// Discord roles. It is cheap and idempotent, so the reconciliation pass runs
// it rather than trying to detect which settlement changed what.
func (s *Service) RecalculateRecords(ctx context.Context) error {
	picks, err := s.Store.RecordPicks(ctx, s.GuildID)
	if err != nil {
		return fmt.Errorf("read eligible picks: %w", err)
	}
	desired := domain.CalculateRecords(picks)
	existing, err := s.Store.ListRecordHolders(ctx, s.GuildID)
	if err != nil {
		return fmt.Errorf("read record holders: %w", err)
	}
	held := map[string]sqlite.RecordHolder{}
	for _, holder := range existing {
		held[holder.Record] = holder
	}
	now := s.now()
	for _, record := range domain.Records() {
		candidate, qualifies := desired[record]
		current, stored := held[string(record)]
		switch {
		case qualifies:
			if stored && current.Active && current.UserID == candidate.UserID && current.Metric == candidate.Metric {
				continue
			}
			err = s.Store.UpsertRecordHolder(ctx, sqlite.RecordHolder{
				GuildID: s.GuildID, Record: string(record), UserID: candidate.UserID,
				Metric: candidate.Metric, Details: candidate.Details, Active: true,
			}, now)
		case stored && current.Active:
			err = s.Store.DeactivateRecordHolder(ctx, s.GuildID, string(record), now)
		default:
			continue
		}
		if err != nil {
			return fmt.Errorf("persist record %s: %w", record, err)
		}
	}
	return s.reconcileRecordRoles(ctx)
}

// reconcileRecordRoles moves each record's Discord role to whoever currently
// holds it. role_user_id is the source of truth for where the role actually
// is, so an interrupted move is finished on the next pass rather than lost.
func (s *Service) reconcileRecordRoles(ctx context.Context) error {
	holders, err := s.Store.ListRecordHolders(ctx, s.GuildID)
	if err != nil {
		return err
	}
	now := s.now()
	var failures error
	for _, holder := range holders {
		roleID := s.RecordRoleIDs[holder.Record]
		if roleID == "" {
			continue
		}
		want := ""
		if holder.Active {
			want = holder.UserID
		}
		if holder.RoleUserID == want {
			continue
		}
		if holder.RoleUserID != "" {
			if err := s.Discord.RemoveGuildMemberRole(ctx, s.GuildID, holder.RoleUserID, roleID); err != nil && !errors.Is(err, ports.ErrNotFound) {
				failures = errors.Join(failures, fmt.Errorf("revoke %s from %s: %w", holder.Record, holder.RoleUserID, err))
				continue
			}
		}
		if want != "" {
			if err := s.Discord.AddGuildMemberRole(ctx, s.GuildID, want, roleID); err != nil {
				// The old holder no longer has the role, so record that before
				// giving up: the next pass then only has to grant it.
				failures = errors.Join(failures, fmt.Errorf("grant %s to %s: %w", holder.Record, want, err))
				if markErr := s.Store.MarkRecordRole(ctx, s.GuildID, holder.Record, "", now); markErr != nil {
					failures = errors.Join(failures, markErr)
				}
				continue
			}
		}
		if err := s.Store.MarkRecordRole(ctx, s.GuildID, holder.Record, want, now); err != nil {
			failures = errors.Join(failures, err)
		}
	}
	return failures
}

// showRecords answers /bet records with the current holders. It reads the
// persisted rows rather than recalculating, so what members see is exactly
// what the roles reflect.
func (s *Service) showRecords(ctx context.Context, in ports.Interaction) error {
	holders, err := s.Store.ListRecordHolders(ctx, s.GuildID)
	if err != nil {
		return s.fail(ctx, in, "read the betting records", err)
	}
	byRecord := map[string]sqlite.RecordHolder{}
	for _, holder := range holders {
		if holder.Active {
			byRecord[holder.Record] = holder
		}
	}
	lines := make([]string, 0, len(domain.Records()))
	for _, record := range domain.Records() {
		holder, ok := byRecord[string(record)]
		if !ok {
			lines = append(lines, fmt.Sprintf("**%s** — nobody qualifies yet", record.Title()))
			continue
		}
		name, err := s.Store.DisplayName(ctx, s.GuildID, holder.UserID)
		if err != nil || name == "" {
			name = "<@" + holder.UserID + ">"
		}
		lines = append(lines, fmt.Sprintf("**%s** — %s (%s)", record.Title(), name, recordMetric(record, holder.Metric)))
	}
	return s.reply(ctx, in, "%s", strings.Join(lines, "\n"))
}

// recordMetric renders a record's stored metric in its own units. Accuracy is
// persisted in basis points so the comparison stays integer-only.
func recordMetric(record domain.Record, metric int64) string {
	switch record {
	case domain.RecordOracle:
		return fmt.Sprintf("%d.%02d%% of the last 10", metric/100, metric%100)
	case domain.RecordHotHand:
		return fmt.Sprintf("%d in a row", metric)
	case domain.RecordHighRoller:
		return fmt.Sprintf("%+d coins", metric)
	}
	return fmt.Sprint(metric)
}
