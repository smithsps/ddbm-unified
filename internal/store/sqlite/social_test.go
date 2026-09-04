package sqlite

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/smithsps/ddbm-unified/internal/domain"
)

func newMenu(t *testing.T, s *Store, id string) domain.RoleMenu {
	t.Helper()
	menu := domain.RoleMenu{ID: id, GuildID: guild, ChannelID: "channel-1", Title: "Chat roles", Nonce: "nonce-" + id}
	if err := s.CreateRoleMenu(context.Background(), menu, at(9)); err != nil {
		t.Fatalf("create menu: %v", err)
	}
	return menu
}

// Every change to a menu has to bump its revision, or a published message
// would never be refreshed to match.
func TestEveryMenuChangeBumpsTheRevision(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	newMenu(t, s, "m1")
	revision := func() int {
		menu, err := s.GetRoleMenu(ctx, "m1")
		if err != nil {
			t.Fatalf("get menu: %v", err)
		}
		return menu.Revision
	}
	first := revision()
	if err := s.AddRoleMenuOption(ctx, guild, domain.RoleMenuOption{MenuID: "m1", RoleID: "r1", Label: "One"}, at(10)); err != nil {
		t.Fatalf("add option: %v", err)
	}
	if second := revision(); second <= first {
		t.Fatalf("adding a role left the revision at %d", second)
	}
	if err := s.UpdateRoleMenu(ctx, guild, "m1", "Renamed", "", at(11)); err != nil {
		t.Fatalf("rename: %v", err)
	}
	third := revision()
	menu, _ := s.GetRoleMenu(ctx, "m1")
	if err := s.DeleteRoleMenuOption(ctx, guild, "m1", menu.Options[0].ID, at(12)); err != nil {
		t.Fatalf("delete option: %v", err)
	}
	if fourth := revision(); fourth <= third {
		t.Fatalf("removing a role left the revision at %d", fourth)
	}
}

func TestOptionsComeBackInDisplayOrder(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	newMenu(t, s, "m1")
	for _, label := range []string{"First", "Second", "Third"} {
		if err := s.AddRoleMenuOption(ctx, guild, domain.RoleMenuOption{MenuID: "m1", RoleID: "role-" + label, Label: label}, at(10)); err != nil {
			t.Fatalf("add %s: %v", label, err)
		}
	}
	menu, err := s.GetRoleMenu(ctx, "m1")
	if err != nil {
		t.Fatalf("get menu: %v", err)
	}
	for i, want := range []string{"First", "Second", "Third"} {
		if menu.Options[i].Label != want {
			t.Fatalf("option %d = %q, want %q", i, menu.Options[i].Label, want)
		}
	}
}

func TestTheSameRoleCannotBeAddedTwice(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	newMenu(t, s, "m1")
	option := domain.RoleMenuOption{MenuID: "m1", RoleID: "r1", Label: "One"}
	if err := s.AddRoleMenuOption(ctx, guild, option, at(10)); err != nil {
		t.Fatalf("add option: %v", err)
	}
	if err := s.AddRoleMenuOption(ctx, guild, option, at(10)); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("second add returned %v, want a conflict", err)
	}
}

// Menu writes are guild-scoped so an ID leaked from another server cannot be
// used to edit or delete a menu here.
func TestMenuWritesAreGuildScoped(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	newMenu(t, s, "m1")
	if err := s.UpdateRoleMenu(ctx, "other-guild", "m1", "Hijacked", "", at(10)); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("cross-guild rename returned %v", err)
	}
	if err := s.DeleteRoleMenu(ctx, "other-guild", "m1"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("cross-guild delete returned %v", err)
	}
	err := s.AddRoleMenuOption(ctx, "other-guild", domain.RoleMenuOption{MenuID: "m1", RoleID: "r1", Label: "One"}, at(10))
	if !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("cross-guild option add returned %v", err)
	}
}

func TestAMenuWhoseMessageVanishedIsRepublished(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	menu := newMenu(t, s, "m1")
	menu.MessageID, menu.AppliedRevision, menu.Status = "message-1", 1, "ok"
	if err := s.UpdateRoleMenuProjection(ctx, menu, at(10)); err != nil {
		t.Fatalf("record publish: %v", err)
	}
	if pending, _ := s.PendingRoleMenus(ctx, guild, at(11), 10); len(pending) != 0 {
		t.Fatalf("a published, current menu was queued: %d", len(pending))
	}
	if err := s.ResetRoleMenuProjection(ctx, "m1", at(12)); err != nil {
		t.Fatalf("reset: %v", err)
	}
	pending, err := s.PendingRoleMenus(ctx, guild, at(13), 10)
	if err != nil {
		t.Fatalf("pending: %v", err)
	}
	if len(pending) != 1 || pending[0].MessageID != "" {
		t.Fatalf("a menu whose message vanished was not requeued: %+v", pending)
	}
	if !pending[0].Published {
		t.Fatal("resetting the message forgot that the menu had been published")
	}
}

func TestAMenuInBackoffIsSkipped(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	menu := newMenu(t, s, "m1")
	menu.Status, menu.LastError, menu.Attempt = "error", "discord said no", 1
	menu.NextRetryAt = at(12)
	if err := s.UpdateRoleMenuProjection(ctx, menu, at(10)); err != nil {
		t.Fatalf("record failure: %v", err)
	}
	if pending, _ := s.PendingRoleMenus(ctx, guild, at(11), 10); len(pending) != 0 {
		t.Fatal("a menu still in backoff was retried early")
	}
	if pending, _ := s.PendingRoleMenus(ctx, guild, at(13), 10); len(pending) != 1 {
		t.Fatal("a menu was not retried once its backoff elapsed")
	}
}

// Re-running /bet alerts on must extend the subscription without making the
// reconciler grant the role a second time.
func TestReEnablingAlertsExtendsWithoutRegranting(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	first := at(9).AddDate(0, 0, 1)
	if err := s.EnableBettingAlert(ctx, guild, "alice", first, at(10)); err != nil {
		t.Fatalf("enable: %v", err)
	}
	if err := s.MarkAlertRoleApplied(ctx, guild, "alice", true, at(10)); err != nil {
		t.Fatalf("mark applied: %v", err)
	}
	second := first.AddDate(0, 0, 1)
	if err := s.EnableBettingAlert(ctx, guild, "alice", second, at(11)); err != nil {
		t.Fatalf("re-enable: %v", err)
	}
	active, err := s.ActiveAlerts(ctx, guild, at(11))
	if err != nil || len(active) != 1 {
		t.Fatalf("active = %d (%v)", len(active), err)
	}
	if !active[0].ExpiresAt.Equal(second) {
		t.Fatalf("expiry = %s, want the extended %s", active[0].ExpiresAt, second)
	}
	if !active[0].RoleApplied {
		t.Fatal("re-enabling cleared the applied flag, so the role would be granted again")
	}
}

func TestAlertsMoveFromActiveToExpired(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	expires := at(9).Add(2 * time.Hour)
	if err := s.EnableBettingAlert(ctx, guild, "alice", expires, at(9)); err != nil {
		t.Fatalf("enable: %v", err)
	}
	if active, _ := s.ActiveAlerts(ctx, guild, at(10)); len(active) != 1 {
		t.Fatal("a fresh subscription was not active")
	}
	if expired, _ := s.ExpiredAlerts(ctx, guild, at(10)); len(expired) != 0 {
		t.Fatal("a fresh subscription was already expired")
	}
	if active, _ := s.ActiveAlerts(ctx, guild, at(12)); len(active) != 0 {
		t.Fatal("a lapsed subscription was still active")
	}
	if expired, _ := s.ExpiredAlerts(ctx, guild, at(12)); len(expired) != 1 {
		t.Fatal("a lapsed subscription was not listed as expired")
	}
	removed, err := s.DisableBettingAlert(ctx, guild, "alice")
	if err != nil || !removed {
		t.Fatalf("disable returned %v (%v), want it to report the removal", removed, err)
	}
	if removed, _ := s.DisableBettingAlert(ctx, guild, "alice"); removed {
		t.Fatal("disabling a subscription that was already gone reported a removal")
	}
}

// A record with no qualifying holder keeps its row so the reconciler still
// knows whose Discord role to take away.
func TestDeactivatingARecordKeepsTheRoleTrail(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	holder := domain.RecordHolder{GuildID: guild, Record: "oracle", UserID: "alice", Metric: 9000}
	if err := s.UpsertRecordHolder(ctx, holder, at(9)); err != nil {
		t.Fatalf("upsert: %v", err)
	}
	if err := s.MarkRecordRole(ctx, guild, "oracle", "alice", at(9)); err != nil {
		t.Fatalf("mark role: %v", err)
	}
	if err := s.DeactivateRecordHolder(ctx, guild, "oracle", at(10)); err != nil {
		t.Fatalf("deactivate: %v", err)
	}
	holders, err := s.ListRecordHolders(ctx, guild)
	if err != nil || len(holders) != 1 {
		t.Fatalf("holders = %d (%v), want the row to survive", len(holders), err)
	}
	if holders[0].Active {
		t.Fatal("the record is still active after being deactivated")
	}
	if holders[0].RoleUserID != "alice" {
		t.Fatalf("role trail = %q, want the member who still has the role", holders[0].RoleUserID)
	}
}

func TestUpsertingARecordDoesNotDisturbTheRoleTrail(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	if err := s.UpsertRecordHolder(ctx, domain.RecordHolder{GuildID: guild, Record: "oracle", UserID: "alice"}, at(9)); err != nil {
		t.Fatalf("upsert: %v", err)
	}
	if err := s.MarkRecordRole(ctx, guild, "oracle", "alice", at(9)); err != nil {
		t.Fatalf("mark role: %v", err)
	}
	if err := s.UpsertRecordHolder(ctx, domain.RecordHolder{GuildID: guild, Record: "oracle", UserID: "bob", Metric: 42}, at(10)); err != nil {
		t.Fatalf("re-upsert: %v", err)
	}
	holders, _ := s.ListRecordHolders(ctx, guild)
	if holders[0].UserID != "bob" || holders[0].Metric != 42 {
		t.Fatalf("holder = %+v, want bob", holders[0])
	}
	if holders[0].RoleUserID != "alice" {
		t.Fatalf("role trail = %q, want alice until the role is actually moved", holders[0].RoleUserID)
	}
}
