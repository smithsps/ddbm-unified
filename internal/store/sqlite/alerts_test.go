package sqlite

import (
	"context"
	"testing"
	"time"
)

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
