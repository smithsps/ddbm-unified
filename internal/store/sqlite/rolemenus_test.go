package sqlite

import (
	"context"
	"errors"
	"testing"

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
