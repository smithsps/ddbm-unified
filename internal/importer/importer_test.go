package importer

import (
	"context"
	"database/sql"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/smithsps/ddbm-unified/internal/store/sqlite"
)

const guild = "guild-1"

// legacySchema is the subset of the Elixir schema the importer reads, copied
// from the shipped migrations. It is duplicated here on purpose: a test that
// silently followed a schema change would stop protecting the cutover.
const legacySchema = `
CREATE TABLE discord_members (id INTEGER PRIMARY KEY, discord_id TEXT NOT NULL, username TEXT NOT NULL, display_name TEXT, guild_id TEXT NOT NULL, inserted_at TEXT NOT NULL, updated_at TEXT NOT NULL);
CREATE TABLE transactions (id TEXT PRIMARY KEY, user_id TEXT NOT NULL, sender_user_id TEXT, token TEXT, amount INTEGER NOT NULL, source TEXT, inserted_at TEXT NOT NULL, updated_at TEXT NOT NULL);
CREATE TABLE ledger_entries (id INTEGER PRIMARY KEY, user_id TEXT NOT NULL, amount INTEGER NOT NULL, reason TEXT NOT NULL, ref_id TEXT, inserted_at TEXT NOT NULL, actor_id TEXT, note TEXT);
CREATE TABLE matches (id INTEGER PRIMARY KEY, guild_id TEXT NOT NULL, title TEXT NOT NULL, subject_discord_id TEXT, created_by TEXT NOT NULL, state TEXT NOT NULL, outcome TEXT, locks_at TEXT, resolved_by TEXT, confirmed_by TEXT, inserted_at TEXT NOT NULL, updated_at TEXT NOT NULL, riot_game_id TEXT, riot_platform_id TEXT, riot_match_id TEXT, game_ended_at TEXT, subject_puuid TEXT, riot_regional_route TEXT, game_started_at TEXT, type TEXT, option_win_label TEXT, option_lose_label TEXT);
CREATE TABLE bets (id INTEGER PRIMARY KEY, match_id INTEGER NOT NULL, user_id TEXT NOT NULL, side TEXT NOT NULL, amount INTEGER NOT NULL, payout INTEGER, status TEXT NOT NULL, inserted_at TEXT NOT NULL, updated_at TEXT NOT NULL);
CREATE TABLE betting_settlements (id INTEGER PRIMARY KEY, match_id INTEGER NOT NULL, outcome TEXT NOT NULL, winning_stakes INTEGER NOT NULL, losing_stakes INTEGER NOT NULL, pool_balance_before INTEGER NOT NULL, pool_delta INTEGER NOT NULL, pool_draw INTEGER NOT NULL, minted INTEGER NOT NULL, settled_at TEXT NOT NULL, inserted_at TEXT NOT NULL, updated_at TEXT NOT NULL);
CREATE TABLE match_subjects (id INTEGER PRIMARY KEY, match_id INTEGER NOT NULL, discord_user_id TEXT NOT NULL, puuid TEXT, display_name TEXT NOT NULL, platform_id TEXT, team_id INTEGER, inserted_at TEXT NOT NULL, updated_at TEXT NOT NULL);
CREATE TABLE riot_links (id INTEGER PRIMARY KEY, discord_user_id TEXT NOT NULL, display_name TEXT NOT NULL, enabled INTEGER NOT NULL, inserted_at TEXT NOT NULL, updated_at TEXT NOT NULL);
CREATE TABLE riot_accounts (id INTEGER PRIMARY KEY, riot_link_id INTEGER NOT NULL, puuid TEXT NOT NULL, game_name TEXT, tag_line TEXT, platform_id TEXT NOT NULL, regional_route TEXT NOT NULL, auto_watch INTEGER NOT NULL, privacy_hidden INTEGER, spectator_status TEXT, inserted_at TEXT NOT NULL, updated_at TEXT NOT NULL);
CREATE TABLE role_menus (id INTEGER PRIMARY KEY, guild_id TEXT NOT NULL, channel_id TEXT NOT NULL, title TEXT NOT NULL, description TEXT, discord_message_id TEXT, inserted_at TEXT NOT NULL, updated_at TEXT NOT NULL);
CREATE TABLE role_menu_options (id INTEGER PRIMARY KEY, menu_id INTEGER NOT NULL, label TEXT NOT NULL, emoji TEXT, role_id TEXT NOT NULL, position INTEGER NOT NULL, inserted_at TEXT NOT NULL, updated_at TEXT NOT NULL);
CREATE TABLE betting_notification_subscriptions (id INTEGER PRIMARY KEY, guild_id TEXT NOT NULL, user_id TEXT NOT NULL, expires_at TEXT NOT NULL, inserted_at TEXT NOT NULL, updated_at TEXT NOT NULL);
CREATE TABLE betting_record_holders (id INTEGER PRIMARY KEY, guild_id TEXT NOT NULL, record TEXT NOT NULL, user_id TEXT NOT NULL, metric INTEGER NOT NULL, details TEXT NOT NULL, inserted_at TEXT NOT NULL, updated_at TEXT NOT NULL, discord_role_user_id TEXT, active INTEGER NOT NULL);
`

// legacyFixture is a small but complete legacy database: two members, token
// gives in both timestamp formats the app wrote over its life, a settled
// League market, a settled prop, and the social tables.
const legacyFixture = `
INSERT INTO discord_members VALUES(1,'alice','alice_raw','Alice','guild-1','2026-01-01T00:00:00Z','2026-01-01T00:00:00Z');
INSERT INTO discord_members VALUES(2,'bob','bob_raw',NULL,'guild-1','2026-01-01T00:00:00Z','2026-01-01T00:00:00Z');
INSERT INTO discord_members VALUES(3,'eve','eve_raw','Eve','other-guild','2026-01-01T00:00:00Z','2026-01-01T00:00:00Z');

INSERT INTO transactions VALUES('t1','alice','bob','carry',1,'SlashCommandGiveToken','2024-12-16 04:05:29','2024-12-16 04:05:29');
INSERT INTO transactions VALUES('t2','bob','alice','toxic',1,'WebGiveToken','2026-02-02T11:00:00Z','2026-02-02T11:00:00Z');
INSERT INTO transactions VALUES('t3','bob',NULL,'carry',1,'Legacy','2026-02-02T11:00:00Z','2026-02-02T11:00:00Z');
INSERT INTO transactions VALUES('t4','bob','bob','carry',1,'Legacy','2026-02-02T11:00:00Z','2026-02-02T11:00:00Z');

INSERT INTO ledger_entries VALUES(1,'alice',500,'starting_grant','grant','2026-02-01T00:00:00Z',NULL,NULL);
INSERT INTO ledger_entries VALUES(2,'bob',500,'starting_grant','grant','2026-02-01T00:00:00Z',NULL,NULL);
INSERT INTO ledger_entries VALUES(3,'alice',-100,'bet_stake','7','2026-02-03T00:00:00Z',NULL,NULL);
INSERT INTO ledger_entries VALUES(4,'bob',-100,'bet_stake','7','2026-02-03T00:00:00Z',NULL,NULL);
INSERT INTO ledger_entries VALUES(5,'alice',200,'bet_payout','7','2026-02-03T01:00:00Z',NULL,NULL);
INSERT INTO ledger_entries VALUES(6,'alice',25,'mystery_reason','x','2026-02-04T00:00:00Z',NULL,NULL);

INSERT INTO matches VALUES(7,'guild-1','Will Alice win?','alice','system','resolved','win',NULL,'system','bob','2026-02-03T00:00:00Z','2026-02-03T01:00:00Z','g1','NA1','NA1_9001','2026-02-03T00:50:00Z','puuid-alice','AMERICAS','2026-02-03T00:10:00Z','league',NULL,NULL);
INSERT INTO matches VALUES(8,'guild-1','Prop','',  'alice','canceled',NULL,NULL,NULL,NULL,'2026-02-05T00:00:00Z','2026-02-05T01:00:00Z',NULL,NULL,NULL,NULL,NULL,NULL,NULL,'prop','Yes','No');
INSERT INTO bets VALUES(1,7,'alice','win',100,100,'won','2026-02-03T00:00:00Z','2026-02-03T01:00:00Z');
INSERT INTO bets VALUES(2,7,'bob','lose',100,0,'lost','2026-02-03T00:00:00Z','2026-02-03T01:00:00Z');
INSERT INTO betting_settlements VALUES(1,7,'win',100,100,0,40,0,60,'2026-02-03T01:00:00Z','2026-02-03T01:00:00Z','2026-02-03T01:00:00Z');
INSERT INTO match_subjects VALUES(1,7,'alice','puuid-alice','Alice','NA1',100,'2026-02-03T00:00:00Z','2026-02-03T00:00:00Z');

INSERT INTO riot_links VALUES(1,'alice','Alice',1,'2026-01-01T00:00:00Z','2026-01-01T00:00:00Z');
INSERT INTO riot_links VALUES(2,'bob','Bob',0,'2026-01-01T00:00:00Z','2026-01-01T00:00:00Z');
INSERT INTO riot_accounts VALUES(1,1,'puuid-alice','Alice','NA1','NA1','AMERICAS',1,0,'unknown','2026-01-01T00:00:00Z','2026-01-01T00:00:00Z');
INSERT INTO riot_accounts VALUES(2,2,'puuid-bob','Bob','NA1','NA1','AMERICAS',1,0,'unknown','2026-01-01T00:00:00Z','2026-01-01T00:00:00Z');

INSERT INTO role_menus VALUES(3,'guild-1','channel-9','Chat Areas','Pick some','message-42','2026-01-01T00:00:00Z','2026-01-01T00:00:00Z');
INSERT INTO role_menu_options VALUES(6,3,'Bakers','🥖','role-1',0,'2026-01-01T00:00:00Z','2026-01-01T00:00:00Z');
INSERT INTO role_menu_options VALUES(7,3,'Football',NULL,'role-2',1,'2026-01-01T00:00:00Z','2026-01-01T00:00:00Z');

INSERT INTO betting_notification_subscriptions VALUES(1,'guild-1','alice','2026-02-10T09:00:00Z','2026-02-09T09:00:00Z','2026-02-09T09:00:00Z');
INSERT INTO betting_record_holders VALUES(1,'guild-1','oracle','alice',9000,'{}','2026-02-01T00:00:00Z','2026-02-01T00:00:00Z','alice',1);
INSERT INTO betting_record_holders VALUES(2,'guild-1','retired_record','bob',1,'{}','2026-02-01T00:00:00Z','2026-02-01T00:00:00Z',NULL,1);
`

func newLegacy(t *testing.T, extra string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "legacy.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("open legacy: %v", err)
	}
	defer db.Close()
	for _, script := range []string{legacySchema, legacyFixture, extra} {
		if script == "" {
			continue
		}
		if _, err := db.Exec(script); err != nil {
			t.Fatalf("seed legacy: %v", err)
		}
	}
	return path
}

func newDestination(t *testing.T) *sqlite.Store {
	t.Helper()
	store, err := sqlite.Open(context.Background(), filepath.Join(t.TempDir(), "go.db"))
	if err != nil {
		t.Fatalf("open destination: %v", err)
	}
	t.Cleanup(func() { store.Close() })
	return store
}

func runImport(t *testing.T, store *sqlite.Store, legacy string, opts ...func(*Options)) *Report {
	t.Helper()
	options := Options{LegacyPath: legacy, GuildID: guild, ResetHour: 9}
	for _, apply := range opts {
		apply(&options)
	}
	report, err := Run(context.Background(), store, options)
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	return report
}

func TestBalancesSurviveTheImport(t *testing.T) {
	store := newDestination(t)
	runImport(t, store, newLegacy(t, ""))
	ctx := context.Background()
	// alice: 500 grant - 100 stake + 200 payout + 25 unrecognised = 625.
	if got, _ := store.Balance(ctx, guild, "alice"); got != 625 {
		t.Fatalf("alice balance = %d, want 625", got)
	}
	if got, _ := store.Balance(ctx, guild, "bob"); got != 400 {
		t.Fatalf("bob balance = %d, want 400", got)
	}
	// The settlement pool was implicit in Elixir and is an account here.
	if got, _ := store.Balance(ctx, guild, marketPoolAccount); got != 40 {
		t.Fatalf("market pool = %d, want the summed legacy pool delta of 40", got)
	}
}

func TestAnUnrecognisedLedgerReasonIsKeptAsAnAdjustment(t *testing.T) {
	store := newDestination(t)
	report := runImport(t, store, newLegacy(t, ""))
	if len(report.Warnings) == 0 || !strings.Contains(strings.Join(report.Warnings, " "), "mystery_reason") {
		t.Fatalf("the unrecognised reason was not reported: %v", report.Warnings)
	}
	var kind string
	err := store.DB().QueryRow("SELECT reason FROM coin_ledger WHERE request_key='legacy:ledger:6'").Scan(&kind)
	if err != nil || kind != "adjustment" {
		t.Fatalf("unrecognised entry kind = %q (%v), want adjustment", kind, err)
	}
}

// The legacy ledger's uniqueness was per user; the Go one is per guild. Two
// members staking on the same match must not collide.
func TestTwoMembersStakingOnOneMatchBothImport(t *testing.T) {
	store := newDestination(t)
	runImport(t, store, newLegacy(t, ""))
	var n int
	if err := store.DB().QueryRow("SELECT count(*) FROM coin_ledger WHERE reason='bet_escrow'").Scan(&n); err != nil {
		t.Fatalf("count escrow entries: %v", err)
	}
	if n != 2 {
		t.Fatalf("%d escrow entries survived, want both", n)
	}
}

func TestTokenGivesAreImportedInBothTimestampFormats(t *testing.T) {
	store := newDestination(t)
	runImport(t, store, newLegacy(t, ""))
	rows, err := store.DB().Query("SELECT request_key, daily_window FROM vanity_claims ORDER BY request_key")
	if err != nil {
		t.Fatalf("read claims: %v", err)
	}
	defer rows.Close()
	windows := map[string]string{}
	for rows.Next() {
		var key, window string
		if err := rows.Scan(&key, &window); err != nil {
			t.Fatal(err)
		}
		windows[key] = window
	}
	// t1 is the old space-separated format at 04:05 UTC, which falls in the
	// window that opened at 09:00 the previous day.
	if got := windows["legacy:tx:t1"]; got != "2024-12-15T09:00:00Z" {
		t.Fatalf("t1 daily window = %q", got)
	}
	if got := windows["legacy:tx:t2"]; got != "2026-02-02T09:00:00Z" {
		t.Fatalf("t2 daily window = %q", got)
	}
	// t3 has no giver and t4 gives to itself: neither is a real claim.
	if _, ok := windows["legacy:tx:t3"]; ok {
		t.Fatal("a senderless token row was imported as a claim")
	}
	if _, ok := windows["legacy:tx:t4"]; ok {
		t.Fatal("a self-give was imported as a claim")
	}
}

func TestOnlyTheNamedGuildsMembersAreImported(t *testing.T) {
	store := newDestination(t)
	runImport(t, store, newLegacy(t, ""))
	if name, _ := store.DisplayName(context.Background(), guild, "alice"); name != "Alice" {
		t.Fatalf("alice display name = %q", name)
	}
	// A member with no nickname falls back to their username.
	if name, _ := store.DisplayName(context.Background(), guild, "bob"); name != "bob_raw" {
		t.Fatalf("bob display name = %q", name)
	}
	if name, _ := store.DisplayName(context.Background(), guild, "eve"); name != "" {
		t.Fatalf("a member of another guild was imported as %q", name)
	}
}

// League history is what the betting records read, so it has to arrive with
// the automatic resolver intact.
func TestLeagueHistoryStaysEligibleForTheRecords(t *testing.T) {
	store := newDestination(t)
	runImport(t, store, newLegacy(t, ""))
	picks, err := store.RecordPicks(context.Background(), guild)
	if err != nil {
		t.Fatalf("record picks: %v", err)
	}
	if len(picks) != 2 {
		t.Fatalf("%d eligible pick(s), want both sides of the League market", len(picks))
	}
	for _, p := range picks {
		if p.MarketID != "lol-NA1_9001" {
			t.Fatalf("market ID = %q, want the ID the Riot poller would choose", p.MarketID)
		}
		if p.UserID == "alice" && (!p.Won || p.Profit != 100) {
			t.Fatalf("alice's winning pick imported as %+v", p)
		}
		if p.UserID == "bob" && (p.Won || p.Profit != -100) {
			t.Fatalf("bob's losing pick imported as %+v", p)
		}
	}
}

func TestRoleMenusKeepTheirPostedMessage(t *testing.T) {
	store := newDestination(t)
	runImport(t, store, newLegacy(t, ""))
	menus, err := store.ListRoleMenus(context.Background(), guild)
	if err != nil || len(menus) != 1 {
		t.Fatalf("%d menu(s) imported (%v), want 1", len(menus), err)
	}
	menu := menus[0]
	if menu.MessageID != "message-42" || !menu.Published {
		t.Fatalf("menu did not keep its posted message: %+v", menu)
	}
	if len(menu.Options) != 2 || menu.Options[0].Label != "Bakers" || menu.Options[0].Emoji != "🥖" {
		t.Fatalf("menu options = %+v", menu.Options)
	}
	if menu.Nonce == "" {
		t.Fatal("an imported menu needs a nonce or none of its buttons will work")
	}
}

func TestRiotWatchesFollowTheLegacyEnabledFlag(t *testing.T) {
	store := newDestination(t)
	runImport(t, store, newLegacy(t, ""))
	accounts, err := store.ListRiotAccounts(context.Background(), guild)
	if err != nil || len(accounts) != 2 {
		t.Fatalf("%d account(s) imported (%v), want 2", len(accounts), err)
	}
	for _, account := range accounts {
		// bob's link was disabled, so his account must not be watched even
		// though the account row itself said auto_watch.
		want := account.DiscordUserID == "alice"
		if account.AutoWatch != want {
			t.Fatalf("%s auto-watch = %v, want %v", account.DiscordUserID, account.AutoWatch, want)
		}
	}
}

func TestUnknownRecordsAreSkippedRatherThanFailingTheRun(t *testing.T) {
	store := newDestination(t)
	report := runImport(t, store, newLegacy(t, ""))
	if report.Skipped["betting_records"] != 1 {
		t.Fatalf("skipped records = %d, want the one unknown record", report.Skipped["betting_records"])
	}
	holders, _ := store.ListRecordHolders(context.Background(), guild)
	if len(holders) != 1 || holders[0].Record != "oracle" || holders[0].RoleUserID != "alice" {
		t.Fatalf("imported holders = %+v", holders)
	}
}

// openMarket is a market that was still taking bets when the Elixir app
// stopped. Its stake has already left its owner's balance.
const openMarket = `
INSERT INTO matches VALUES(9,'guild-1','Still open','','alice','open',NULL,NULL,NULL,NULL,'2026-02-06T00:00:00Z','2026-02-06T00:00:00Z',NULL,NULL,NULL,NULL,NULL,NULL,NULL,'prop',NULL,NULL);
INSERT INTO bets VALUES(3,9,'bob','win',75,NULL,'active','2026-02-06T00:00:00Z','2026-02-06T00:00:00Z');
INSERT INTO ledger_entries VALUES(7,'bob',-75,'bet_stake','9','2026-02-06T00:00:00Z',NULL,NULL);`

// An unsettled market is closed out: the stake goes back and the market is not
// imported, so no coins are stranded behind a market that no longer exists.
func TestAnUnsettledMarketIsRefundedAndDropped(t *testing.T) {
	store := newDestination(t)
	report := runImport(t, store, newLegacy(t, openMarket))
	// 500 grant - 100 settled stake - 75 open stake + 75 refund.
	if got, _ := store.Balance(context.Background(), guild, "bob"); got != 400 {
		t.Fatalf("bob balance = %d, want the open stake returned", got)
	}
	var markets int
	if err := store.DB().QueryRow("SELECT count(*) FROM markets WHERE id='legacy-9'").Scan(&markets); err != nil {
		t.Fatalf("count refunded markets: %v", err)
	}
	if markets != 0 {
		t.Fatal("a refunded market was imported anyway")
	}
	// The report has to name what it called off, not just count it.
	warnings := strings.Join(report.Warnings, " ")
	if !strings.Contains(warnings, "Still open") {
		t.Fatalf("the report did not name the closed market: %v", report.Warnings)
	}
}

// Refunding is a ledger entry keyed on the bet, so a second run must not pay
// the stake back twice.
func TestARefundIsNotPaidTwice(t *testing.T) {
	legacy := newLegacy(t, openMarket)
	store := newDestination(t)
	runImport(t, store, legacy)
	runImport(t, store, legacy)
	if got, _ := store.Balance(context.Background(), guild, "bob"); got != 400 {
		t.Fatalf("bob balance = %d after two runs, want the stake returned once", got)
	}
}

func TestRunningTwiceChangesNothing(t *testing.T) {
	legacy := newLegacy(t, openMarket)
	store := newDestination(t)
	runImport(t, store, legacy)
	before := snapshot(t, store)
	runImport(t, store, legacy)
	if after := snapshot(t, store); after != before {
		t.Fatalf("a second run changed the database:\n%s\nto\n%s", before, after)
	}
}

func TestADryRunWritesNothing(t *testing.T) {
	store := newDestination(t)
	empty := snapshot(t, store)
	report := runImport(t, store, newLegacy(t, ""), func(o *Options) { o.DryRun = true })
	if report.Imported["coin_ledger"] == 0 {
		t.Fatal("a dry run should still report what it would import")
	}
	if got := snapshot(t, store); got != empty {
		t.Fatalf("a dry run wrote: %s", got)
	}
}

// snapshot is a comparable summary of everything the importer writes.
func snapshot(t *testing.T, store *sqlite.Store) string {
	t.Helper()
	var b strings.Builder
	for _, table := range []string{"coin_ledger", "vanity_claims", "markets", "bets", "settlement_lines",
		"guild_members", "role_menus", "role_menu_options", "riot_accounts", "betting_alerts", "betting_records"} {
		var n int
		if err := store.DB().QueryRow("SELECT count(*) FROM " + table).Scan(&n); err != nil {
			t.Fatalf("count %s: %v", table, err)
		}
		b.WriteString(table + "=" + strconv.Itoa(n) + " ")
	}
	var balances string
	rows, err := store.DB().Query("SELECT user_id, balance FROM coin_accounts ORDER BY user_id")
	if err != nil {
		t.Fatalf("read balances: %v", err)
	}
	defer rows.Close()
	for rows.Next() {
		var user string
		var balance int64
		if err := rows.Scan(&user, &balance); err != nil {
			t.Fatal(err)
		}
		balances += user + ":" + strconv.FormatInt(balance, 10) + " "
	}
	return b.String() + balances
}
