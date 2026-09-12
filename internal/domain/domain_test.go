package domain

import (
	"testing"
	"time"
)

func TestVanityWindowsAtNineUTC(t *testing.T) {
	before := time.Date(2026, 9, 2, 8, 59, 0, 0, time.UTC)
	if got := WindowStart(before, DefaultResetHour, false); !got.Equal(time.Date(2026, 9, 1, 9, 0, 0, 0, time.UTC)) {
		t.Fatalf("before boundary: %v", got)
	}
	after := time.Date(2026, 9, 2, 9, 0, 0, 0, time.UTC)
	if got := WindowStart(after, DefaultResetHour, true); !got.Equal(time.Date(2026, 8, 31, 9, 0, 0, 0, time.UTC)) {
		t.Fatalf("weekly: %v", got)
	}
}
func TestVanityLimits(t *testing.T) {
	if !CanClaimVanity(VanityCarry, 2, 999) || CanClaimVanity(VanityCarry, 3, 0) {
		t.Fatal("carry daily limit")
	}
	if !CanClaimVanity(VanityLeader, 0, 2) || CanClaimVanity(VanityLeader, 0, 3) {
		t.Fatal("leader weekly limit")
	}
}

func TestVoyeurcusIsRestrictedToOneGiver(t *testing.T) {
	giverID, ok := VanityVoyeurcus.RestrictedGiver()
	if !ok || giverID != VoyeurcusGiverID {
		t.Fatalf("voyeurcus restricted giver = %q, %v; want %q, true", giverID, ok, VoyeurcusGiverID)
	}
	if _, ok := VanityCarry.RestrictedGiver(); ok {
		t.Fatal("carry must not be restricted to a giver")
	}
}
func TestLegacyProfitAndAudit(t *testing.T) {
	if p, c := LegacyProfit(10, 100, 1); p != 10 || c != 0 {
		t.Fatalf("floor: p=%d c=%d", p, c)
	}
	if p, c := LegacyProfit(10, 1, 100); p != 50 || c != 50 {
		t.Fatalf("cap: p=%d c=%d", p, c)
	}
	a := LegacyAudit(100, 20, []int64{10, 10}, 20)
	if a.CappedProfit != 100 || a.Profit != 100 || a.PotSurplus != 0 || a.Minted != 0 {
		t.Fatalf("audit: %+v", a)
	}
}

func TestWindowStartHonoursAConfiguredResetHour(t *testing.T) {
	// 10:30 UTC is yesterday's day while the economy turns over at 11:00.
	before := time.Date(2026, 9, 2, 10, 30, 0, 0, time.UTC)
	if got := WindowStart(before, 11, false); !got.Equal(time.Date(2026, 9, 1, 11, 0, 0, 0, time.UTC)) {
		t.Fatalf("before an 11:00 turnover: %v", got)
	}
	after := time.Date(2026, 9, 2, 11, 0, 0, 0, time.UTC)
	if got := WindowStart(after, 11, false); !got.Equal(after) {
		t.Fatalf("at an 11:00 turnover: %v", got)
	}
	if got := WindowStart(after, 99, false); !got.Equal(time.Date(2026, 9, 2, 9, 0, 0, 0, time.UTC)) {
		t.Fatalf("an out-of-range hour must fall back to the default: %v", got)
	}
}
