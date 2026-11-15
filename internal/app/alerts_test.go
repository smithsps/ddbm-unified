package app

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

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
	svc.announceMarket(ctx, "unused", "new market: **Nobody is listening**")
	fake.mu.Lock()
	quiet := len(fake.notices)
	fake.mu.Unlock()
	if quiet != 0 {
		t.Fatalf("announced to nobody: %d notice(s)", quiet)
	}
	handle(t, svc, command("alice", "bet", "alerts", map[string]string{"state": "on"}))
	id := gambleMarket(t, svc, "")
	svc.announceMarket(ctx, id, "new market: **Will it rain?**")
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if len(fake.notices) != 1 || !strings.Contains(fake.notices[0], "<@&"+alertRole+">") {
		t.Fatalf("notices = %q, want one role ping", fake.notices)
	}
}

func TestFailedAlertOptOutIsRetriedByReconciliation(t *testing.T) {
	s, f, _, _ := newSocialService(t)
	handle(t, s, command("alice", "bet", "alerts", map[string]string{"state": "on"}))
	f.roleErr = errors.New("Discord unavailable")
	handle(t, s, command("alice", "bet", "alerts", map[string]string{"state": "off"}))
	if !f.hasRole("alice", alertRole) {
		t.Fatal("fake should retain role on failure")
	}
	f.roleErr = nil
	if err := s.reconcileAlerts(context.Background()); err != nil {
		t.Fatal(err)
	}
	if f.hasRole("alice", alertRole) {
		t.Fatal("opt-out was not repaired")
	}
}
