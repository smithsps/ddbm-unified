package app

import (
	"context"
	"database/sql"
	"strings"
	"testing"
	"time"

	"github.com/smithsps/ddbm-unified/internal/store/sqlite"
)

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
