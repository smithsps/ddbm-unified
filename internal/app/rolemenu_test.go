package app

import (
	"context"
	"strings"
	"testing"

	"github.com/smithsps/ddbm-unified/internal/discord"
	"github.com/smithsps/ddbm-unified/internal/domain"
	"github.com/smithsps/ddbm-unified/internal/ports"
	"github.com/smithsps/ddbm-unified/internal/store/sqlite"
)

func member(fake *fakeDiscord, userID string) {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	fake.members[userID] = true
}

func component(user, customID string) ports.Interaction {
	interactionSeq++
	return ports.Interaction{
		ID: "interaction-" + string(rune('a'+interactionSeq%26)), GuildID: testGuild, ChannelID: testChannel,
		Kind: ports.InteractionComponent, User: ports.User{ID: user, Username: user},
		CustomID: customID, Options: map[string]string{}, Values: map[string]string{},
	}
}

// ---------------------------------------------------------- role menus ---

func TestARoleMenuPanelTogglesRolesBothWays(t *testing.T) {
	svc, fake, store, _ := newSocialService(t)
	ctx := context.Background()
	member(fake, "alice")
	menuID := seedMenu(t, svc, store, "role-bakers", "Bakers")
	menu, _ := store.GetRoleMenu(ctx, menuID)
	identity := discord.RoleMenuIdentity{MenuID: menuID, Nonce: menu.Nonce}

	handle(t, svc, component("alice", identity.CustomID("open", "")))
	if !strings.Contains(fake.lastReply(t), "Chat roles") {
		t.Fatalf("the launcher did not open a panel: %q", fake.lastReply(t))
	}
	handle(t, svc, component("alice", identity.CustomID("toggle", "role-bakers")))
	if !fake.hasRole("alice", "role-bakers") {
		t.Fatal("the first toggle did not add the role")
	}
	handle(t, svc, component("alice", identity.CustomID("toggle", "role-bakers")))
	if fake.hasRole("alice", "role-bakers") {
		t.Fatal("the second toggle did not remove the role")
	}
}

// A custom ID is user-supplied data. Nothing but a role actually on the menu
// may ever be granted through it.
func TestARoleNotOnTheMenuCannotBeGranted(t *testing.T) {
	svc, fake, store, _ := newSocialService(t)
	ctx := context.Background()
	member(fake, "mallory")
	menuID := seedMenu(t, svc, store, "role-bakers", "Bakers")
	menu, _ := store.GetRoleMenu(ctx, menuID)
	identity := discord.RoleMenuIdentity{MenuID: menuID, Nonce: menu.Nonce}

	handle(t, svc, component("mallory", identity.CustomID("toggle", "role-admin")))
	if fake.hasRole("mallory", "role-admin") {
		t.Fatal("a forged custom ID granted a role that is not on the menu")
	}
	if reply := fake.lastReply(t); !strings.Contains(reply, "not on this menu") {
		t.Fatalf("reply = %q", reply)
	}
}

func TestAStaleMenuNonceIsInert(t *testing.T) {
	svc, fake, store, _ := newSocialService(t)
	member(fake, "alice")
	menuID := seedMenu(t, svc, store, "role-bakers", "Bakers")
	stale := discord.RoleMenuIdentity{MenuID: menuID, Nonce: "not-the-current-nonce"}
	handle(t, svc, component("alice", stale.CustomID("toggle", "role-bakers")))
	if fake.hasRole("alice", "role-bakers") {
		t.Fatal("a button from a replaced menu still changed roles")
	}
	if reply := fake.lastReply(t); !strings.Contains(reply, "replaced") {
		t.Fatalf("reply = %q", reply)
	}
}

// An unpublished menu must stay off the channel until an admin posts it, so an
// admin can finish building it first.
func TestReconciliationLeavesAnUnpublishedMenuAlone(t *testing.T) {
	svc, fake, store, _ := newSocialService(t)
	ctx := context.Background()
	menuID := seedMenu(t, svc, store, "role-bakers", "Bakers")
	if err := svc.reconcileRoleMenus(ctx); err != nil {
		t.Fatalf("reconcile role menus: %v", err)
	}
	fake.mu.Lock()
	posted := fake.created
	fake.mu.Unlock()
	if posted != 0 {
		t.Fatalf("reconciliation posted %d unpublished menu(s)", posted)
	}
	if err := svc.ProjectRoleMenu(ctx, menuID); err != nil {
		t.Fatalf("publish: %v", err)
	}
	menu, _ := store.GetRoleMenu(ctx, menuID)
	if !menu.Published || menu.MessageID == "" {
		t.Fatalf("publishing did not record the message: %+v", menu)
	}
	// Once published, a later edit is picked up by reconciliation.
	if err := store.UpdateRoleMenu(ctx, testGuild, menuID, "Chat roles v2", "", svc.now()); err != nil {
		t.Fatalf("rename: %v", err)
	}
	pending, _ := store.PendingRoleMenus(ctx, testGuild, svc.now(), 10)
	if len(pending) != 1 {
		t.Fatalf("a renamed published menu was not queued for refresh: %d", len(pending))
	}
}

func seedMenu(t *testing.T, svc *Service, store *sqlite.Store, roleID, label string) string {
	t.Helper()
	ctx := context.Background()
	menuID, err := svc.CreateRoleMenu(ctx, testChannel, "Chat roles", "Pick what you want")
	if err != nil {
		t.Fatalf("create menu: %v", err)
	}
	err = store.AddRoleMenuOption(ctx, testGuild, domain.RoleMenuOption{
		MenuID: menuID, RoleID: roleID, Label: label,
	}, svc.now())
	if err != nil {
		t.Fatalf("add option: %v", err)
	}
	return menuID
}
