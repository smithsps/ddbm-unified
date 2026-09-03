package domain

import "testing"

// pick builds a settled bet. profit is signed, matching what the store hands
// the calculation: a loss contributes its negative stake.
func pick(user string, won bool, stake, profit int64) RecordPick {
	return RecordPick{UserID: user, Won: won, Stake: stake, Profit: profit}
}

func TestOracleNeedsFivePicksAndRanksByRecentAccuracy(t *testing.T) {
	// "1" is perfect but has only four picks; "2" qualifies with five.
	picks := []RecordPick{}
	for i := 0; i < 4; i++ {
		picks = append(picks, pick("1", true, 100, 100))
	}
	for i := 0; i < 5; i++ {
		picks = append(picks, pick("2", i < 3, 100, 100))
	}
	records := CalculateRecords(picks)
	holder, ok := records[RecordOracle]
	if !ok {
		t.Fatal("nobody holds the accuracy record")
	}
	if holder.UserID != "2" {
		t.Fatalf("oracle = %s, want the member with five eligible picks", holder.UserID)
	}
	if holder.Metric != 6000 {
		t.Fatalf("metric = %d, want 3 of 5 as basis points", holder.Metric)
	}
}

func TestOracleOnlyCountsTheMostRecentTen(t *testing.T) {
	// Newest first: ten straight wins, then a long tail of losses that must
	// not dilute the recent window.
	picks := []RecordPick{}
	for i := 0; i < 10; i++ {
		picks = append(picks, pick("1", true, 50, 50))
	}
	for i := 0; i < 20; i++ {
		picks = append(picks, pick("1", false, 50, -50))
	}
	holder := CalculateRecords(picks)[RecordOracle]
	if holder.Metric != 10000 {
		t.Fatalf("metric = %d, want a perfect recent ten", holder.Metric)
	}
}

func TestHotHandCountsOnlyTheLeadingStreak(t *testing.T) {
	picks := []RecordPick{
		pick("1", true, 10, 10), pick("1", true, 10, 10), pick("1", false, 10, -10),
		pick("1", true, 10, 10), pick("1", true, 10, 10), pick("1", true, 10, 10),
	}
	holder, ok := CalculateRecords(picks)[RecordHotHand]
	if !ok {
		t.Fatal("nobody holds the streak record")
	}
	if holder.Metric != 2 {
		t.Fatalf("streak = %d, want only the two most recent wins", holder.Metric)
	}
}

func TestASingleWinIsNotAStreak(t *testing.T) {
	picks := []RecordPick{pick("1", true, 10, 10), pick("1", false, 10, -10)}
	if _, ok := CalculateRecords(picks)[RecordHotHand]; ok {
		t.Fatal("one win should not be enough to hold the streak record")
	}
}

func TestHighRollerNeedsAProfitAndTakesTheLargest(t *testing.T) {
	picks := []RecordPick{
		pick("1", true, 100, 400),
		pick("2", true, 100, 100), pick("2", false, 900, -900),
		pick("3", false, 10, -10),
	}
	holder, ok := CalculateRecords(picks)[RecordHighRoller]
	if !ok {
		t.Fatal("nobody holds the profit record")
	}
	if holder.UserID != "1" || holder.Metric != 400 {
		t.Fatalf("high roller = %s with %d, want 1 with 400", holder.UserID, holder.Metric)
	}
}

func TestNobodyHoldsARecordWithoutQualifyingPicks(t *testing.T) {
	records := CalculateRecords(nil)
	if len(records) != 0 {
		t.Fatalf("empty history produced %d record holder(s)", len(records))
	}
}

// A tie must resolve the same way every pass, or the reconciler would move the
// Discord role back and forth forever.
func TestATieIsBrokenStablyByTheLowerSnowflake(t *testing.T) {
	picks := []RecordPick{}
	for _, user := range []string{"200", "100"} {
		for i := 0; i < 5; i++ {
			picks = append(picks, pick(user, true, 100, 100))
		}
	}
	first := CalculateRecords(picks)[RecordOracle]
	if first.UserID != "100" {
		t.Fatalf("tie went to %s, want the lower snowflake", first.UserID)
	}
	// Same input in the other order must still give the same answer.
	reversed := make([]RecordPick, len(picks))
	for i, p := range picks {
		reversed[len(picks)-1-i] = p
	}
	if second := CalculateRecords(reversed)[RecordOracle]; second.UserID != first.UserID {
		t.Fatalf("the tiebreak is order-dependent: %s then %s", first.UserID, second.UserID)
	}
}

func TestDetailsCarryTheSupportingNumbers(t *testing.T) {
	picks := []RecordPick{pick("1", true, 10, 10), pick("1", true, 10, 10), pick("1", false, 10, -10)}
	holder := CalculateRecords(picks)[RecordHotHand]
	want := `{"active_streak":2,"eligible_net_profit":10,"eligible_picks":3,"eligible_wins":2,"recent_picks":3,"recent_wins":2}`
	if holder.Details != want {
		t.Fatalf("details = %s, want %s", holder.Details, want)
	}
}
