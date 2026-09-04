package app

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/smithsps/ddbm-unified/internal/discord"
	"github.com/smithsps/ddbm-unified/internal/domain"
	"github.com/smithsps/ddbm-unified/internal/ports"
	"github.com/smithsps/ddbm-unified/internal/store/sqlite"
)

const (
	alertRole  = "role-alerts"
	oracleRole = "role-oracle"
)

// newSocialService wires the optional roles the plain fixture leaves off.
func newSocialService(t *testing.T) (*Service, *fakeDiscord, *sqlite.Store, *fixedClock) {
	t.Helper()
	svc, fake, store, clock := newService(t)
	svc.AlertRoleID = alertRole
	svc.RecordRoleIDs = map[string]string{"oracle": oracleRole}
	return svc, fake, store, clock
}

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

// ------------------------------------------------------------ alerts ---

func TestAlertsGrantTheRoleUntilTheDayResets(t *testing.T) {
	svc, fake, store, clock := newSocialService(t)
	ctx := context.Background()
	handle(t, svc, command("alice", "bet", "alerts", map[string]string{"state": "on"}))
	if !fake.hasRole("alice", alertRole) {
		t.Fatal("opting in did not grant the alert role")
	}
	active, err := store.ActiveAlerts(ctx, testGuild, clock.Now())
	if err != nil || len(active) != 1 {
		t.Fatalf("active alerts = %d (%v), want 1", len(active), err)
	}
	// The store's reset hour is 09:00 UTC and the fixture clock is 12:00, so
	// the opt-in must expire at 09:00 the following day.
	want := time.Date(2026, 9, 3, 9, 0, 0, 0, time.UTC)
	if !active[0].ExpiresAt.Equal(want) {
		t.Fatalf("expiry = %s, want %s", active[0].ExpiresAt, want)
	}
	if !active[0].RoleApplied {
		t.Fatal("the granted role was not recorded, so it would be granted again")
	}
}

func TestTurningAlertsOffRemovesTheRole(t *testing.T) {
	svc, fake, _, _ := newSocialService(t)
	handle(t, svc, command("alice", "bet", "alerts", map[string]string{"state": "on"}))
	handle(t, svc, command("alice", "bet", "alerts", map[string]string{"state": "off"}))
	if fake.hasRole("alice", alertRole) {
		t.Fatal("opting out left the alert role in place")
	}
	if reply := fake.lastReply(t); !strings.Contains(reply, "off") {
		t.Fatalf("reply = %q", reply)
	}
	// A second opt-out has nothing to remove and must say so.
	handle(t, svc, command("alice", "bet", "alerts", map[string]string{"state": "off"}))
	if reply := fake.lastReply(t); !strings.Contains(reply, "not signed up") {
		t.Fatalf("repeat opt-out reply = %q", reply)
	}
}

// A Discord failure must not lose the subscription: the row stands and the
// reconciliation pass finishes the job.
func TestAFailedRoleGrantIsRepairedByReconciliation(t *testing.T) {
	svc, fake, store, clock := newSocialService(t)
	ctx := context.Background()
	fake.mu.Lock()
	fake.roleErr = errors.New("discord is having a moment")
	fake.mu.Unlock()

	handle(t, svc, command("alice", "bet", "alerts", map[string]string{"state": "on"}))
	if active, _ := store.ActiveAlerts(ctx, testGuild, clock.Now()); len(active) != 1 || active[0].RoleApplied {
		t.Fatal("a failed grant should leave the subscription pending, not applied")
	}
	fake.mu.Lock()
	fake.roleErr = nil
	fake.mu.Unlock()
	if err := svc.reconcileAlerts(ctx); err != nil {
		t.Fatalf("reconcile alerts: %v", err)
	}
	if !fake.hasRole("alice", alertRole) {
		t.Fatal("reconciliation did not grant the pending alert role")
	}
}

func TestAnExpiredSubscriptionLosesTheRoleAndTheRow(t *testing.T) {
	svc, fake, store, clock := newSocialService(t)
	ctx := context.Background()
	handle(t, svc, command("alice", "bet", "alerts", map[string]string{"state": "on"}))
	clock.advance(48 * time.Hour)
	if err := svc.reconcileAlerts(ctx); err != nil {
		t.Fatalf("reconcile alerts: %v", err)
	}
	if fake.hasRole("alice", alertRole) {
		t.Fatal("an expired subscription kept its role")
	}
	if expired, _ := store.ExpiredAlerts(ctx, testGuild, clock.Now()); len(expired) != 0 {
		t.Fatalf("%d expired subscription(s) survived reconciliation", len(expired))
	}
}

func TestAMarketAnnouncementPingsOnlyWhenSomeoneIsSubscribed(t *testing.T) {
	svc, fake, _, _ := newSocialService(t)
	ctx := context.Background()
	svc.announceMarket(ctx, "Nobody is listening")
	fake.mu.Lock()
	quiet := len(fake.notices)
	fake.mu.Unlock()
	if quiet != 0 {
		t.Fatalf("announced to nobody: %d notice(s)", quiet)
	}
	handle(t, svc, command("alice", "bet", "alerts", map[string]string{"state": "on"}))
	svc.announceMarket(ctx, "Will it rain?")
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if len(fake.notices) != 1 || !strings.Contains(fake.notices[0], "<@&"+alertRole+">") {
		t.Fatalf("notices = %q, want one role ping", fake.notices)
	}
}

// ----------------------------------------------------------- records ---

func TestRecordRolesFollowTheHolder(t *testing.T) {
	svc, fake, store, clock := newSocialService(t)
	ctx := context.Background()
	seedLeagueHistory(t, store, clock, "alice", 5, true)
	if err := svc.RecalculateRecords(ctx); err != nil {
		t.Fatalf("recalculate: %v", err)
	}
	if !fake.hasRole("alice", oracleRole) {
		t.Fatal("the accuracy record did not reach its holder")
	}
	// A better record moves the role, and the previous holder loses it.
	seedLeagueHistory(t, store, clock, "bob", 5, true)
	// alice now has a loss on top, so bob's perfect five wins outright.
	seedLeagueHistory(t, store, clock, "alice", 5, false)
	if err := svc.RecalculateRecords(ctx); err != nil {
		t.Fatalf("recalculate: %v", err)
	}
	if fake.hasRole("alice", oracleRole) || !fake.hasRole("bob", oracleRole) {
		t.Fatalf("record role did not move: alice=%v bob=%v",
			fake.hasRole("alice", oracleRole), fake.hasRole("bob", oracleRole))
	}
	holders, _ := store.ListRecordHolders(ctx, testGuild)
	for _, holder := range holders {
		if holder.Record == "oracle" && holder.RoleUserID != "bob" {
			t.Fatalf("stored role holder = %q, want bob", holder.RoleUserID)
		}
	}
}

// Only markets the poller settled by itself count. A market a human resolved
// must not be able to hand out a record role.
func TestManuallyResolvedMarketsDoNotMoveRecords(t *testing.T) {
	svc, _, store, clock := newSocialService(t)
	ctx := context.Background()
	seedSettledMarket(t, store, clock, "carol", true, "an-admin", false)
	if err := svc.RecalculateRecords(ctx); err != nil {
		t.Fatalf("recalculate: %v", err)
	}
	picks, err := store.RecordPicks(ctx, testGuild)
	if err != nil {
		t.Fatalf("record picks: %v", err)
	}
	if len(picks) != 0 {
		t.Fatalf("a manually resolved market produced %d eligible pick(s)", len(picks))
	}
}

func TestShowRecordsNamesTheHolders(t *testing.T) {
	svc, fake, store, clock := newSocialService(t)
	seedLeagueHistory(t, store, clock, "alice", 5, true)
	if err := svc.RecalculateRecords(context.Background()); err != nil {
		t.Fatalf("recalculate: %v", err)
	}
	handle(t, svc, command("bob", "bet", "records", nil))
	reply := fake.lastReply(t)
	// Five straight wins qualify alice for all three records at once.
	for _, want := range []string{"The Oracle", "Hot Hand", "High Roller", "alice", "5 in a row", "+500 coins"} {
		if !strings.Contains(reply, want) {
			t.Fatalf("records reply is missing %q: %s", want, reply)
		}
	}
}

func TestShowRecordsSaysWhenNobodyQualifies(t *testing.T) {
	svc, fake, _, _ := newSocialService(t)
	handle(t, svc, command("bob", "bet", "records", nil))
	if reply := fake.lastReply(t); strings.Count(reply, "nobody qualifies yet") != 3 {
		t.Fatalf("records reply = %q", reply)
	}
}

// seedLeagueHistory writes n automatically-settled League markets for one
// member, all won or all lost.
func seedLeagueHistory(t *testing.T, store *sqlite.Store, clock *fixedClock, user string, n int, won bool) {
	t.Helper()
	for i := 0; i < n; i++ {
		seedSettledMarket(t, store, clock, user, won, "riot", true)
	}
}

var seededMarkets int

// seedSettledMarket writes the settled shape the records read directly, which
// keeps these tests independent of the whole resolve/confirm path.
func seedSettledMarket(t *testing.T, store *sqlite.Store, clock *fixedClock, user string, won bool, resolver string, league bool) {
	t.Helper()
	seededMarkets++
	id := "seed-" + string(rune('A'+seededMarkets%26)) + "-" + time.Duration(seededMarkets).String()
	at := clock.Now().Add(time.Duration(seededMarkets) * time.Minute).UTC().Format(time.RFC3339Nano)
	stake, profit, wonInt := int64(100), int64(0), 0
	if won {
		profit, wonInt = 100, 1
	}
	err := store.WithImmediateTx(context.Background(), func(c *sql.Conn) error {
		if _, err := c.ExecContext(context.Background(), `
INSERT INTO markets(id,guild_id,creator_id,title,win_label,lose_label,state,winning_side,resolved_by,created_at,resolved_at)
VALUES(?,?,?,?,'Win','Loss','resolved','win',?,?,?)`, id, testGuild, "system", "seeded", resolver, at, at); err != nil {
			return err
		}
		if league {
			if _, err := c.ExecContext(context.Background(), `
INSERT INTO riot_markets(market_id,game_id,match_id,platform_id,regional_route,subject_puuid,state,game_ended_at,created_at,updated_at)
VALUES(?,?,?,'NA1','AMERICAS','puuid','settled',?,?,?)`, id, id, "NA1_"+id, at, at, at); err != nil {
				return err
			}
		}
		_, err := c.ExecContext(context.Background(), `
INSERT INTO settlement_lines(market_id,user_id,stake,payout,profit,won,created_at) VALUES(?,?,?,?,?,?,?)`,
			id, user, stake, stake+profit, profit, wonInt, at)
		return err
	})
	if err != nil {
		t.Fatalf("seed settled market: %v", err)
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
