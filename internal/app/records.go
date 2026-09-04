package app

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/smithsps/ddbm-unified/internal/domain"
	"github.com/smithsps/ddbm-unified/internal/ports"
)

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
	held := map[string]domain.RecordHolder{}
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
			err = s.Store.UpsertRecordHolder(ctx, domain.RecordHolder{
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
	byRecord := map[string]domain.RecordHolder{}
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
