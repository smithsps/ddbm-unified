// Package importer copies a legacy Elixir DDBM database into the Go schema.
// It is a one-shot cutover tool, not a sync: it reads the old database, writes
// everything in a single transaction, and is safe to re-run because every
// insert is keyed on a deterministic legacy identifier.
package importer

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/smithsps/ddbm-unified/internal/discord"
	"github.com/smithsps/ddbm-unified/internal/domain"
	"github.com/smithsps/ddbm-unified/internal/store/sqlite"
	_ "modernc.org/sqlite"
)

// Options configures one import run. GuildID is required because several
// legacy tables (the coin ledger, vanity tokens, Riot links) predate the
// multi-guild columns the Go schema uses everywhere.
type Options struct {
	LegacyPath string
	GuildID    string
	ResetHour  int
	DryRun     bool
}

// Report is a per-table account of what the run did.
type Report struct {
	Imported map[string]int
	Skipped  map[string]int
	Warnings []string
}

func newReport() *Report {
	return &Report{Imported: map[string]int{}, Skipped: map[string]int{}}
}

func (r *Report) add(table string, n int)  { r.Imported[table] += n }
func (r *Report) skip(table string, n int) { r.Skipped[table] += n }
func (r *Report) warn(format string, args ...any) {
	r.Warnings = append(r.Warnings, fmt.Sprintf(format, args...))
}

// String renders the report in the order the tables are written.
func (r *Report) String() string {
	tables := make([]string, 0, len(r.Imported)+len(r.Skipped))
	seen := map[string]bool{}
	for _, set := range []map[string]int{r.Imported, r.Skipped} {
		for table := range set {
			if !seen[table] {
				seen[table], tables = true, append(tables, table)
			}
		}
	}
	sort.Strings(tables)
	var b strings.Builder
	for _, table := range tables {
		fmt.Fprintf(&b, "%-22s imported %5d   skipped %5d\n", table, r.Imported[table], r.Skipped[table])
	}
	for _, warning := range r.Warnings {
		fmt.Fprintf(&b, "warning: %s\n", warning)
	}
	return b.String()
}

// Run reads the legacy database and writes it into dst. Everything is read
// first and written in one transaction, so a failure leaves the destination
// untouched.
func Run(ctx context.Context, dst *sqlite.Store, opts Options) (*Report, error) {
	if opts.LegacyPath == "" {
		return nil, errors.New("importer: a legacy database path is required")
	}
	if opts.GuildID == "" {
		return nil, errors.New("importer: a guild ID is required")
	}
	legacy, err := sql.Open("sqlite", opts.LegacyPath+"?_pragma=query_only(1)&mode=ro")
	if err != nil {
		return nil, err
	}
	defer legacy.Close()
	if err := legacy.PingContext(ctx); err != nil {
		return nil, fmt.Errorf("open legacy database: %w", err)
	}
	src := &source{db: legacy, opts: opts, report: newReport()}
	plan, err := src.read(ctx)
	if err != nil {
		return src.report, err
	}
	if opts.DryRun {
		src.report.warn("dry run: nothing was written")
		return src.report, nil
	}
	err = dst.WithImmediateTx(ctx, func(c *sql.Conn) error { return plan.write(ctx, c) })
	return src.report, err
}

type source struct {
	db     *sql.DB
	opts   Options
	report *Report
}

// statement is one prepared insert plus its arguments. Collecting them lets
// the whole import run inside a single destination transaction.
type statement struct {
	sql  string
	args []any
}

type plan struct {
	guildID    string
	statements []statement
	balances   map[string]int64
	updatedAt  string
}

func (p *plan) exec(query string, args ...any) {
	p.statements = append(p.statements, statement{sql: query, args: args})
}

func (p *plan) write(ctx context.Context, c *sql.Conn) error {
	for _, s := range p.statements {
		if _, err := c.ExecContext(ctx, s.sql, s.args...); err != nil {
			return fmt.Errorf("%s: %w", firstLine(s.sql), err)
		}
	}
	// Balances are written once, from the summed ledger, so no intermediate
	// state can trip the non-negative balance check.
	users := make([]string, 0, len(p.balances))
	for user := range p.balances {
		users = append(users, user)
	}
	sort.Strings(users)
	for _, user := range users {
		if _, err := c.ExecContext(ctx, `
INSERT INTO coin_accounts(guild_id,user_id,balance,updated_at) VALUES(?,?,?,?)
ON CONFLICT(guild_id,user_id) DO UPDATE SET balance=excluded.balance,updated_at=excluded.updated_at`,
			p.guildID, user, p.balances[user], p.updatedAt); err != nil {
			return fmt.Errorf("coin_accounts: %w", err)
		}
	}
	return nil
}

func firstLine(query string) string {
	query = strings.TrimSpace(query)
	if i := strings.IndexByte(query, '\n'); i > 0 {
		return query[:i]
	}
	return query
}

// read pulls every legacy table into an ordered list of inserts. Reading
// completely before writing keeps the destination transaction short and lets
// validation failures abort before anything is committed.
func (s *source) read(ctx context.Context) (*plan, error) {
	p := &plan{guildID: s.opts.GuildID, balances: map[string]int64{}, updatedAt: stamp(time.Now())}
	for _, step := range []func(context.Context, *plan) error{
		s.members, s.vanity, s.ledger, s.refunds, s.markets, s.riotAccounts, s.roleMenus, s.alerts, s.records,
	} {
		if err := step(ctx, p); err != nil {
			return nil, err
		}
	}
	return p, nil
}

func (s *source) members(ctx context.Context, p *plan) error {
	rows, err := s.db.QueryContext(ctx, `
SELECT discord_id, coalesce(nullif(display_name,''), username), coalesce(inserted_at,''), coalesce(updated_at,'')
FROM discord_members WHERE guild_id=?`, s.opts.GuildID)
	if err != nil {
		return err
	}
	defer rows.Close()
	count := 0
	for rows.Next() {
		var userID, name, joined, updated string
		if err := rows.Scan(&userID, &name, &joined, &updated); err != nil {
			return err
		}
		p.exec(`INSERT INTO guild_members(guild_id,user_id,display_name,joined_at,updated_at) VALUES(?,?,?,?,?)
ON CONFLICT(guild_id,user_id) DO UPDATE SET display_name=excluded.display_name,updated_at=excluded.updated_at`,
			s.opts.GuildID, userID, name, legacyTime(joined), legacyTime(updated))
		count++
	}
	s.report.add("guild_members", count)
	return rows.Err()
}

// vanity copies the append-only token ledger. A row without a sender predates
// the give command and has no giver to attribute it to, so it is skipped
// rather than invented.
func (s *source) vanity(ctx context.Context, p *plan) error {
	rows, err := s.db.QueryContext(ctx, `
SELECT coalesce(id, 'rowid-'||rowid), user_id, coalesce(sender_user_id,''), coalesce(token,''),
       coalesce(amount,1), coalesce(inserted_at,'')
FROM transactions ORDER BY inserted_at, id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	imported, skipped, multi := 0, 0, 0
	for rows.Next() {
		var id, recipient, giver, token, inserted string
		var amount int
		if err := rows.Scan(&id, &recipient, &giver, &token, &amount, &inserted); err != nil {
			return err
		}
		kind := domain.VanityType(token)
		if _, err := kind.Limit(); err != nil || giver == "" || giver == recipient {
			skipped++
			continue
		}
		if amount != 1 {
			multi++
		}
		at := legacyTimeValue(inserted)
		p.exec(`INSERT INTO vanity_claims(guild_id,giver_id,recipient_id,kind,request_key,claimed_at,daily_window,weekly_window)
VALUES(?,?,?,?,?,?,?,?) ON CONFLICT(request_key) DO NOTHING`,
			s.opts.GuildID, giver, recipient, token, "legacy:tx:"+id, stamp(at),
			stamp(domain.WindowStart(at, s.opts.ResetHour, false)),
			stamp(domain.WindowStart(at, s.opts.ResetHour, true)))
		imported++
	}
	s.report.add("vanity_claims", imported)
	s.report.skip("vanity_claims", skipped)
	if multi > 0 {
		s.report.warn("%d token transaction(s) had an amount other than 1 and were imported as a single claim each", multi)
	}
	return rows.Err()
}

// legacyReasons maps the old ledger vocabulary onto the Go entry kinds.
// Anything unrecognised becomes an adjustment so no coins are lost.
var legacyReasons = map[string]domain.EntryKind{
	"starting_grant": domain.EntryGrant,
	"daily_claim":    domain.EntryDaily,
	"bet_stake":      domain.EntryBetEscrow,
	"bet_payout":     domain.EntryBetPayout,
	"bet_refund":     domain.EntryBetRefund,
	"admin_adjust":   domain.EntryAdjustment,
}

// ledger copies the coin ledger verbatim and remembers the resulting balance
// per member. The legacy reference is not reused: it was unique per user,
// while the Go ledger requires it to be unique per guild.
func (s *source) ledger(ctx context.Context, p *plan) error {
	rows, err := s.db.QueryContext(ctx, `
SELECT id, user_id, amount, reason, coalesce(ref_id,''), coalesce(inserted_at,'') FROM ledger_entries ORDER BY id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	imported, skipped, unknown := 0, 0, map[string]int{}
	for rows.Next() {
		var id int64
		var userID, reason, ref, inserted string
		var amount int64
		if err := rows.Scan(&id, &userID, &amount, &reason, &ref, &inserted); err != nil {
			return err
		}
		if amount == 0 {
			skipped++
			continue
		}
		kind, known := legacyReasons[reason]
		if !known {
			kind = domain.EntryAdjustment
			unknown[reason]++
		}
		key := "legacy:ledger:" + strconv.FormatInt(id, 10)
		p.exec(`INSERT INTO coin_ledger(guild_id,account,amount,reason,ref,request_key,created_at) VALUES(?,?,?,?,?,?,?)
ON CONFLICT(request_key) DO NOTHING`,
			s.opts.GuildID, userID, amount, string(kind), legacyRef(id, reason, ref), key, legacyTime(inserted))
		p.balances[userID] += amount
		imported++
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for reason, count := range unknown {
		s.report.warn("%d ledger entries had the unrecognised reason %q and were imported as adjustments", count, reason)
	}
	// The betting pool is a real account in the Go schema; the Elixir app kept
	// it implicit in its settlement rows. Seeding it stops the first Go
	// settlement from minting coins the pool could have funded.
	pool, err := s.poolBalance(ctx)
	if err != nil {
		return err
	}
	if pool > 0 {
		p.exec(`INSERT INTO coin_ledger(guild_id,account,amount,reason,ref,request_key,created_at) VALUES(?,?,?,?,?,?,?)
ON CONFLICT(request_key) DO NOTHING`,
			s.opts.GuildID, marketPoolAccount, pool, "market_pool", "legacy:pool", "legacy:pool", p.updatedAt)
		p.balances[marketPoolAccount] += pool
		s.report.add("market_pool", 1)
	}
	s.report.add("coin_ledger", imported)
	s.report.skip("coin_ledger", skipped)
	for user, balance := range p.balances {
		if balance < 0 {
			s.report.warn("%s has a negative legacy balance of %d and was imported as 0", user, balance)
			p.balances[user] = 0
		}
	}
	return nil
}

// marketPoolAccount must match the account the settlement path credits.
const marketPoolAccount = "_market_pool"

func (s *source) poolBalance(ctx context.Context) (int64, error) {
	var pool sql.NullInt64
	err := s.db.QueryRowContext(ctx, "SELECT sum(pool_delta) FROM betting_settlements").Scan(&pool)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}
	return pool.Int64, nil
}

// refunds closes out markets that were never settled. Their stakes have
// already left their owners' balances and there is no market on the other side
// once the Elixir app is gone, so each stake is credited back and the market
// itself is not imported. Money is conserved either way; nothing is destroyed.
func (s *source) refunds(ctx context.Context, p *plan) error {
	rows, err := s.db.QueryContext(ctx, `
SELECT b.id, b.user_id, b.amount, m.id, m.title FROM bets b JOIN matches m ON m.id=b.match_id
WHERE m.state NOT IN ('resolved','canceled') AND b.status='active' ORDER BY b.id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	count := 0
	closed := map[int64]string{}
	for rows.Next() {
		var id, matchID int64
		var userID, title string
		var amount int64
		if err := rows.Scan(&id, &userID, &amount, &matchID, &title); err != nil {
			return err
		}
		closed[matchID] = title
		if amount <= 0 {
			continue
		}
		key := "legacy:refund:" + strconv.FormatInt(id, 10)
		p.exec(`INSERT INTO coin_ledger(guild_id,account,amount,reason,ref,request_key,created_at) VALUES(?,?,?,?,?,?,?)
ON CONFLICT(request_key) DO NOTHING`,
			s.opts.GuildID, userID, amount, string(domain.EntryBetRefund), key, key, p.updatedAt)
		p.balances[userID] += amount
		count++
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if count > 0 {
		s.report.warn("refunded %d stake(s) and did not import %d unsettled market(s): %s",
			count, len(closed), describeMarkets(closed))
	}
	s.report.add("refunds", count)
	return nil
}

// describeMarkets names the markets a run closed out, so the operator can see
// exactly which bets were called off rather than just a count.
func describeMarkets(markets map[int64]string) string {
	ids := make([]int64, 0, len(markets))
	for id := range markets {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	named := make([]string, 0, len(ids))
	for _, id := range ids {
		named = append(named, fmt.Sprintf("#%d %q", id, markets[id]))
	}
	return strings.Join(named, ", ")
}

// markets copies settled history so the betting records and the market list
// survive the cutover. Unsettled markets never reach here: they are either
// refused or refunded.
func (s *source) markets(ctx context.Context, p *plan) error {
	rows, err := s.db.QueryContext(ctx, `
SELECT id, coalesce(title,''), coalesce(subject_discord_id,''), created_by, state, coalesce(outcome,''),
       coalesce(resolved_by,''), coalesce(confirmed_by,''), coalesce(option_win_label,''), coalesce(option_lose_label,''),
       coalesce(locks_at,''), coalesce(inserted_at,''), coalesce(updated_at,''), coalesce(riot_match_id,''), coalesce(riot_game_id,''),
       coalesce(riot_platform_id,''), coalesce(riot_regional_route,''), coalesce(subject_puuid,''),
       coalesce(game_started_at,''), coalesce(game_ended_at,'')
FROM matches WHERE state IN ('resolved','canceled') ORDER BY id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	ids := map[int64]string{}
	count := 0
	for rows.Next() {
		var id int64
		var title, subject, creator, state, outcome, resolvedBy, confirmedBy string
		var winLabel, loseLabel, locksAt, inserted, updated string
		var matchID, gameID, platform, route, subjectPUUID, gameStarted, gameEnded string
		if err := rows.Scan(&id, &title, &subject, &creator, &state, &outcome, &resolvedBy, &confirmedBy,
			&winLabel, &loseLabel, &locksAt, &inserted, &updated, &matchID, &gameID, &platform, &route,
			&subjectPUUID, &gameStarted, &gameEnded); err != nil {
			return err
		}
		marketID := legacyMarketID(id, matchID)
		ids[id] = marketID
		if winLabel == "" {
			winLabel = "Win"
		}
		if loseLabel == "" {
			loseLabel = "Loss"
		}
		p.exec(`INSERT INTO markets(id,guild_id,creator_id,subject_id,title,win_label,lose_label,state,winning_side,
 resolved_by,confirmed_by,locks_at,created_at,resolved_at,confirmed_at,revision)
VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,1) ON CONFLICT(id) DO NOTHING`,
			marketID, s.opts.GuildID, creator, subject, title, winLabel, loseLabel, state,
			nullable(outcome), nullable(resolverFor(resolvedBy)), nullable(confirmedBy), nullable(legacyTime(locksAt)),
			legacyTime(inserted), nullable(legacyTime(updated)), nullable(legacyTime(updated)))
		if matchID != "" {
			p.exec(`INSERT INTO riot_markets(market_id,game_id,match_id,platform_id,regional_route,subject_puuid,state,
 game_started_at,game_ended_at,created_at,updated_at)
VALUES(?,?,?,?,?,?,'settled',?,?,?,?) ON CONFLICT(market_id) DO NOTHING`,
				marketID, defaultTo(gameID, matchID), matchID, platform, route, subjectPUUID,
				nullable(legacyTime(gameStarted)), nullable(legacyTime(gameEnded)),
				legacyTime(inserted), legacyTime(updated))
		}
		count++
	}
	if err := rows.Err(); err != nil {
		return err
	}
	s.report.add("markets", count)
	if err := s.marketSubjects(ctx, p, ids); err != nil {
		return err
	}
	return s.bets(ctx, p, ids)
}

// resolverFor maps the legacy automatic resolver onto the Go one. Betting
// records only count markets the poller settled, so this decides whether
// imported League history can move a record role.
func resolverFor(resolvedBy string) string {
	if resolvedBy == "system" {
		return "riot"
	}
	return resolvedBy
}

func (s *source) marketSubjects(ctx context.Context, p *plan, ids map[int64]string) error {
	rows, err := s.db.QueryContext(ctx, `
SELECT match_id, discord_user_id, coalesce(puuid,''), display_name, coalesce(platform_id,''), coalesce(team_id,0)
FROM match_subjects ORDER BY id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	count := 0
	for rows.Next() {
		var matchID int64
		var userID, puuid, name, platform string
		var team int
		if err := rows.Scan(&matchID, &userID, &puuid, &name, &platform, &team); err != nil {
			return err
		}
		marketID, ok := ids[matchID]
		if !ok || puuid == "" {
			s.report.skip("riot_market_subjects", 1)
			continue
		}
		p.exec(`INSERT INTO riot_market_subjects(market_id,puuid,discord_user_id,display_name,platform_id,team_id)
VALUES(?,?,?,?,?,?) ON CONFLICT(market_id,puuid) DO NOTHING`, marketID, puuid, userID, name, platform, team)
		count++
	}
	s.report.add("riot_market_subjects", count)
	return rows.Err()
}

// legacyBetStatus maps the old bet vocabulary. Anything that is neither a win
// nor a loss on a settled market was given back, which is 'refunded' here.
func legacyBetStatus(status string) string {
	switch status {
	case "won", "lost":
		return status
	default:
		return "refunded"
	}
}

func (s *source) bets(ctx context.Context, p *plan, ids map[int64]string) error {
	rows, err := s.db.QueryContext(ctx, `
SELECT match_id, user_id, side, amount, coalesce(payout,0), status, coalesce(inserted_at,''), coalesce(updated_at,'')
FROM bets ORDER BY id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	bets, lines := 0, 0
	for rows.Next() {
		var matchID int64
		var userID, side, status, inserted, updated string
		var amount, payout int64
		if err := rows.Scan(&matchID, &userID, &side, &amount, &payout, &status, &inserted, &updated); err != nil {
			return err
		}
		marketID, ok := ids[matchID]
		if !ok {
			s.report.skip("bets", 1)
			continue
		}
		mapped := legacyBetStatus(status)
		won := mapped == "won"
		winnings := int64(0)
		if won {
			winnings = payout
		}
		p.exec(`INSERT INTO bets(market_id,user_id,side,stake,status,winnings,created_at,updated_at)
VALUES(?,?,?,?,?,?,?,?) ON CONFLICT(market_id,user_id) DO NOTHING`,
			marketID, userID, side, amount, mapped, winnings, legacyTime(inserted), legacyTime(updated))
		bets++
		// A settlement line is the record the betting records read. Only a
		// decided bet has one; a refund left the member exactly as they were.
		if mapped == "won" || mapped == "lost" {
			p.exec(`INSERT INTO settlement_lines(market_id,user_id,stake,payout,profit,won,created_at)
VALUES(?,?,?,?,?,?,?) ON CONFLICT(market_id,user_id) DO NOTHING`,
				marketID, userID, amount, amount+winnings, winnings, boolInt(won), legacyTime(updated))
			lines++
		}
	}
	s.report.add("bets", bets)
	s.report.add("settlement_lines", lines)
	return rows.Err()
}

func (s *source) riotAccounts(ctx context.Context, p *plan) error {
	rows, err := s.db.QueryContext(ctx, `
SELECT l.discord_user_id, l.display_name, l.enabled, a.puuid, coalesce(a.game_name,''), coalesce(a.tag_line,''),
       a.platform_id, a.regional_route, a.auto_watch, coalesce(a.spectator_status,''),
       coalesce(a.inserted_at,''), coalesce(a.updated_at,'')
FROM riot_accounts a JOIN riot_links l ON l.id=a.riot_link_id ORDER BY a.id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	count := 0
	for rows.Next() {
		var userID, name, puuid, gameName, tagLine, platform, route, status, inserted, updated string
		var enabled, autoWatch int
		if err := rows.Scan(&userID, &name, &enabled, &puuid, &gameName, &tagLine, &platform, &route,
			&autoWatch, &status, &inserted, &updated); err != nil {
			return err
		}
		p.exec(`INSERT INTO riot_accounts(guild_id,discord_user_id,display_name,puuid,game_name,tag_line,platform_id,
 regional_route,auto_watch,spectator_status,created_at,updated_at)
VALUES(?,?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(guild_id,puuid) DO NOTHING`,
			s.opts.GuildID, userID, name, puuid, gameName, tagLine, platform, route,
			boolInt(enabled == 1 && autoWatch == 1), status, legacyTime(inserted), legacyTime(updated))
		count++
	}
	s.report.add("riot_accounts", count)
	return rows.Err()
}

// roleMenus keeps the posted Discord message. The Go bot edits it in place on
// the first reconciliation pass, so members keep the message they already know
// and its stale Elixir buttons are replaced.
func (s *source) roleMenus(ctx context.Context, p *plan) error {
	rows, err := s.db.QueryContext(ctx, `
SELECT id, channel_id, title, coalesce(description,''), coalesce(discord_message_id,''),
       coalesce(inserted_at,''), coalesce(updated_at,'')
FROM role_menus WHERE guild_id=? ORDER BY id`, s.opts.GuildID)
	if err != nil {
		return err
	}
	defer rows.Close()
	ids := map[int64]string{}
	for rows.Next() {
		var legacyID int64
		var channelID, title, description, messageID, inserted, updated string
		if err := rows.Scan(&legacyID, &channelID, &title, &description, &messageID, &inserted, &updated); err != nil {
			return err
		}
		// The id is derived from the legacy one so a second run collides with
		// the first instead of posting the menu all over again.
		menuID := "legacy-" + strconv.FormatInt(legacyID, 10)
		nonce, err := discord.NewRoleMenuNonce()
		if err != nil {
			return err
		}
		ids[legacyID] = menuID
		p.exec(`INSERT INTO role_menus(id,guild_id,channel_id,title,description,nonce,published,message_id,
 revision,applied_revision,status,created_at,updated_at)
VALUES(?,?,?,?,?,?,?,?,1,0,'pending',?,?) ON CONFLICT(id) DO NOTHING`,
			menuID, s.opts.GuildID, channelID, title, description, nonce,
			boolInt(messageID != ""), nullable(messageID), legacyTime(inserted), legacyTime(updated))
	}
	if err := rows.Err(); err != nil {
		return err
	}
	s.report.add("role_menus", len(ids))
	return s.roleMenuOptions(ctx, p, ids)
}

func (s *source) roleMenuOptions(ctx context.Context, p *plan, ids map[int64]string) error {
	rows, err := s.db.QueryContext(ctx, `
SELECT menu_id, label, coalesce(emoji,''), role_id, position, coalesce(inserted_at,'') FROM role_menu_options ORDER BY menu_id, position, id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	count := 0
	for rows.Next() {
		var menuID int64
		var label, emoji, roleID, inserted string
		var position int
		if err := rows.Scan(&menuID, &label, &emoji, &roleID, &position, &inserted); err != nil {
			return err
		}
		target, ok := ids[menuID]
		if !ok {
			s.report.skip("role_menu_options", 1)
			continue
		}
		p.exec(`INSERT INTO role_menu_options(menu_id,role_id,label,emoji,position,created_at) VALUES(?,?,?,?,?,?)
ON CONFLICT(menu_id,role_id) DO NOTHING`, target, roleID, label, emoji, position, legacyTime(inserted))
		count++
	}
	s.report.add("role_menu_options", count)
	return rows.Err()
}

func (s *source) alerts(ctx context.Context, p *plan) error {
	rows, err := s.db.QueryContext(ctx, `
SELECT user_id, expires_at, coalesce(inserted_at,''), coalesce(updated_at,'') FROM betting_notification_subscriptions WHERE guild_id=?`, s.opts.GuildID)
	if err != nil {
		return err
	}
	defer rows.Close()
	count := 0
	for rows.Next() {
		var userID, expires, inserted, updated string
		if err := rows.Scan(&userID, &expires, &inserted, &updated); err != nil {
			return err
		}
		// role_applied is left false on purpose: the Go reconciler grants the
		// role, which also repairs anyone the Elixir app never got to.
		p.exec(`INSERT INTO betting_alerts(guild_id,user_id,expires_at,created_at,updated_at) VALUES(?,?,?,?,?)
ON CONFLICT(guild_id,user_id) DO NOTHING`,
			s.opts.GuildID, userID, legacyTime(expires), legacyTime(inserted), legacyTime(updated))
		count++
	}
	s.report.add("betting_alerts", count)
	return rows.Err()
}

func (s *source) records(ctx context.Context, p *plan) error {
	rows, err := s.db.QueryContext(ctx, `
SELECT record, user_id, metric, coalesce(details,'{}'), active, coalesce(discord_role_user_id,''), coalesce(updated_at,'')
FROM betting_record_holders WHERE guild_id=?`, s.opts.GuildID)
	if err != nil {
		return err
	}
	defer rows.Close()
	count, skipped := 0, 0
	for rows.Next() {
		var record, userID, details, roleUserID, updated string
		var metric int64
		var active int
		if err := rows.Scan(&record, &userID, &metric, &details, &active, &roleUserID, &updated); err != nil {
			return err
		}
		if !knownRecord(record) {
			skipped++
			continue
		}
		p.exec(`INSERT INTO betting_records(guild_id,record,user_id,metric,details,active,role_user_id,updated_at)
VALUES(?,?,?,?,?,?,?,?) ON CONFLICT(guild_id,record) DO NOTHING`,
			s.opts.GuildID, record, userID, metric, details, active, nullable(roleUserID), legacyTime(updated))
		count++
	}
	s.report.add("betting_records", count)
	s.report.skip("betting_records", skipped)
	return rows.Err()
}

func knownRecord(record string) bool {
	for _, known := range domain.Records() {
		if string(known) == record {
			return true
		}
	}
	return false
}

// legacyMarketID keeps a League market on the identifier the Riot poller would
// choose, so a re-poll of the same game cannot open a duplicate market.
func legacyMarketID(id int64, matchID string) string {
	if matchID != "" {
		return "lol-" + matchID
	}
	return "legacy-" + strconv.FormatInt(id, 10)
}

// legacyRef keeps the old reason and reference visible while guaranteeing the
// per-guild uniqueness the Go ledger requires.
func legacyRef(id int64, reason, ref string) string {
	out := "legacy:" + strconv.FormatInt(id, 10) + ":" + reason
	if ref != "" {
		out += ":" + ref
	}
	return out
}

// legacyTime normalises the two timestamp shapes the Elixir app wrote over its
// life. An unparseable value becomes empty so the caller can decide whether
// the column is nullable.
func legacyTime(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	return stamp(legacyTimeValue(value))
}

func legacyTimeValue(value string) time.Time {
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02 15:04:05.999999", "2006-01-02 15:04:05", "2006-01-02"} {
		if t, err := time.Parse(layout, strings.TrimSpace(value)); err == nil {
			return t.UTC()
		}
	}
	return time.Time{}
}

func stamp(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339Nano)
}

// nullable turns an empty string into a SQL NULL, which several destination
// columns distinguish from the empty string.
func nullable(value string) any {
	if value == "" {
		return nil
	}
	return value
}

func defaultTo(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}

func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}
