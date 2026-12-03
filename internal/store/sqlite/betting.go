package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/smithsps/ddbm-unified/internal/domain"
)

func (s *Store) CreateMarket(ctx context.Context, r domain.CreateMarketRequest) error {
	if r.ActorID == "" || r.RequestKey == "" || r.Now.IsZero() {
		return errors.New("market request needs actor, key, and time")
	}
	if err := r.Market.Valid(); err != nil {
		return err
	}
	if r.ActorID != r.Market.CreatedBy {
		return domain.ErrConflict
	}
	return s.WithImmediateTx(ctx, func(c *sql.Conn) error {
		if ok, err := receipt(ctx, c, r.RequestKey); err != nil {
			return err
		} else if ok {
			return nil
		}
		if err := insertMarket(ctx, c, r); err != nil {
			return err
		}
		return eventReceipt(ctx, c, r.Market.ID, 1, r.ActorID, "created", "", r.RequestKey, r.Now)
	})
}
func insertMarket(ctx context.Context, c *sql.Conn, r domain.CreateMarketRequest) error {
	_, err := c.ExecContext(ctx, "INSERT INTO markets(id,guild_id,creator_id,subject_id,title,win_label,lose_label,state,locks_at,created_at,revision) VALUES(?,?,?,?,?,?,?,?,?,?,1)", r.Market.ID, r.Market.GuildID, r.Market.CreatedBy, r.Market.SubjectID, r.Market.Title, r.Market.WinLabel, r.Market.LoseLabel, domain.MarketOpen, nullTime(r.Market.LocksAt), now(r.Now))
	return err
}

func (s *Store) GetMarket(ctx context.Context, guildID, id string) (m domain.Market, err error) {
	var created, locked, resolved, confirmed string
	var state string
	err = s.db.QueryRowContext(ctx, "SELECT id,guild_id,title,creator_id,win_label,lose_label,state,coalesce(winning_side,''),revision,created_at,coalesce(locks_at,''),coalesce(resolved_at,''),coalesce(confirmed_at,''),coalesce(subject_id,'') FROM markets WHERE guild_id=? AND id=?", guildID, id).Scan(&m.ID, &m.GuildID, &m.Title, &m.CreatedBy, &m.WinLabel, &m.LoseLabel, &state, &m.WinningSide, &m.Revision, &created, &locked, &resolved, &confirmed, &m.SubjectID)
	if errors.Is(err, sql.ErrNoRows) {
		return m, domain.ErrNotFound
	}
	if err != nil {
		return m, err
	}
	m.State = domain.MarketState(state)
	m.CreatedAt = parseTime(created)
	m.LocksAt = parseTime(locked)
	m.ResolvedAt = parseTime(resolved)
	m.ConfirmedAt = parseTime(confirmed)
	return m, nil
}
func (s *Store) BetExists(ctx context.Context, marketID, userID string) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM bets WHERE market_id=? AND user_id=?", marketID, userID).Scan(&n)
	return n > 0, err
}
func (s *Store) MarketCreator(ctx context.Context, guildID, marketID string) (string, error) {
	var id string
	err := s.db.QueryRowContext(ctx, "SELECT creator_id FROM markets WHERE guild_id=? AND id=?", guildID, marketID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", domain.ErrNotFound
	}
	return id, err
}
func (s *Store) PlaceBet(ctx context.Context, r domain.PlaceBetRequest) (out domain.Bet, err error) {
	if r.GuildID == "" || r.MarketID == "" || r.UserID == "" || r.RequestKey == "" || r.Amount <= 0 || r.Now.IsZero() || (r.Side != domain.SideWin && r.Side != domain.SideLose) {
		return out, errors.New("invalid bet request")
	}
	err = s.WithImmediateTx(ctx, func(c *sql.Conn) error {
		var bid int64
		if e := c.QueryRowContext(ctx, "SELECT bet_id FROM bet_requests WHERE request_key=?", r.RequestKey).Scan(&bid); e == nil {
			return scanBet(ctx, c, bid, &out)
		} else if !errors.Is(e, sql.ErrNoRows) {
			return e
		}
		var state, locks string
		var side string
		var stake int64
		e := c.QueryRowContext(ctx, "SELECT state,coalesce(locks_at,'') FROM markets WHERE id=? AND guild_id=?", r.MarketID, r.GuildID).Scan(&state, &locks)
		if errors.Is(e, sql.ErrNoRows) {
			return domain.ErrNotFound
		}
		if e != nil {
			return e
		}
		if state != string(domain.MarketOpen) || (!parseTime(locks).IsZero() && !r.Now.Before(parseTime(locks))) {
			return domain.ErrMarketClosed
		}
		e = c.QueryRowContext(ctx, "SELECT side,stake FROM bets WHERE market_id=? AND user_id=?", r.MarketID, r.UserID).Scan(&side, &stake)
		if e == nil && side != r.Side {
			return domain.ErrSideTaken
		}
		if e != nil && !errors.Is(e, sql.ErrNoRows) {
			return e
		}
		// A same-side top-up is a second escrow debit for the same market and
		// user, so the ledger reference carries the request key: (guild, reason,
		// ref) stays unique while remaining replay-safe.
		_, e = s.creditConn(ctx, c, domain.CreditRequest{GuildID: r.GuildID, UserID: r.UserID, Amount: -r.Amount, Kind: domain.EntryBetEscrow, Reference: r.MarketID + ":" + r.UserID + ":" + r.RequestKey, RequestKey: r.RequestKey + ":escrow", Now: r.Now})
		if e != nil {
			return e
		}
		if side == "" {
			res, e := c.ExecContext(ctx, "INSERT INTO bets(market_id,user_id,side,stake,created_at,updated_at) VALUES(?,?,?,?,?,?)", r.MarketID, r.UserID, r.Side, r.Amount, now(r.Now), now(r.Now))
			if e != nil {
				return e
			}
			bid, _ = res.LastInsertId()
		} else {
			if _, e = c.ExecContext(ctx, "UPDATE bets SET stake=stake+?,updated_at=? WHERE market_id=? AND user_id=?", r.Amount, now(r.Now), r.MarketID, r.UserID); e != nil {
				return e
			}
			e = c.QueryRowContext(ctx, "SELECT id FROM bets WHERE market_id=? AND user_id=?", r.MarketID, r.UserID).Scan(&bid)
			if e != nil {
				return e
			}
		}
		if _, e = c.ExecContext(ctx, "INSERT INTO bet_requests(request_key,bet_id) VALUES(?,?)", r.RequestKey, bid); e != nil {
			return e
		}
		return scanBet(ctx, c, bid, &out)
	})
	return out, err
}
func scanBet(ctx context.Context, c *sql.Conn, id int64, out *domain.Bet) error {
	var stamp string
	err := c.QueryRowContext(ctx, "SELECT id,market_id,user_id,side,stake,created_at FROM bets WHERE id=?", id).Scan(&out.ID, &out.MarketID, &out.UserID, &out.Side, &out.Stake, &stamp)
	out.CreatedAt = parseTime(stamp)
	return err
}

func (s *Store) LockMarket(ctx context.Context, r domain.LockMarketRequest) error {
	return s.transition(ctx, r.GuildID, r.MarketID, r.ActorID, r.RequestKey, r.Now, domain.MarketOpen, domain.MarketLocked, "locked", "")
}
func (s *Store) LockDueMarkets(ctx context.Context, guildID string, at time.Time) (int, error) {
	// The cursor is drained before any transition runs: each transition opens
	// its own writing connection, and SQLite refuses to commit one while this
	// query still holds a read lock.
	rows, err := s.db.QueryContext(ctx, "SELECT id FROM markets WHERE guild_id=? AND state='open' AND locks_at IS NOT NULL AND locks_at<=?", guildID, now(at))
	if err != nil {
		return 0, err
	}
	ids := []string{}
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return 0, err
		}
		ids = append(ids, id)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return 0, err
	}
	if err = rows.Close(); err != nil {
		return 0, err
	}
	n := 0
	for _, id := range ids {
		if err = s.transition(ctx, guildID, id, "system", "lock-due:"+id+":"+now(at), at, domain.MarketOpen, domain.MarketLocked, "locked", ""); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}
func (s *Store) ResolveMarket(ctx context.Context, r domain.ResolveMarketRequest) error {
	if r.WinningSide != domain.SideWin && r.WinningSide != domain.SideLose {
		return errors.New("invalid winning side")
	}
	m, err := s.GetMarket(ctx, r.GuildID, r.MarketID)
	if err != nil {
		return err
	}
	if m.State != domain.MarketOpen && m.State != domain.MarketLocked {
		return domain.ErrConflict
	}
	return s.transition(ctx, r.GuildID, r.MarketID, r.ActorID, r.RequestKey, r.Now, m.State, domain.MarketPendingConfirmation, "pending_confirmation", r.WinningSide)
}
func (s *Store) transition(ctx context.Context, guild, id, actor, key string, when time.Time, from, to domain.MarketState, event, payload string) error {
	if when.IsZero() || guild == "" || id == "" || actor == "" || key == "" {
		return errors.New("invalid market transition")
	}
	return s.WithImmediateTx(ctx, func(c *sql.Conn) error {
		if yes, e := receipt(ctx, c, key); e != nil {
			return e
		} else if yes {
			return nil
		}
		var revision int
		if e := c.QueryRowContext(ctx, "SELECT revision FROM markets WHERE id=? AND guild_id=? AND state=?", id, guild, from).Scan(&revision); errors.Is(e, sql.ErrNoRows) {
			return domain.ErrConflict
		} else if e != nil {
			return e
		}
		revision++
		q := "UPDATE markets SET state=?,revision=?,locks_at=CASE WHEN ?='locked' THEN ? ELSE locks_at END,resolved_by=CASE WHEN ?='pending_confirmation' THEN ? ELSE resolved_by END,winning_side=CASE WHEN ?='pending_confirmation' THEN ? ELSE winning_side END,resolved_at=CASE WHEN ?='pending_confirmation' THEN ? ELSE resolved_at END WHERE id=?"
		if _, e := c.ExecContext(ctx, q, to, revision, to, now(when), to, actor, to, payload, to, now(when), id); e != nil {
			return e
		}
		return eventReceipt(ctx, c, id, revision, actor, event, payload, key, when)
	})
}
func receipt(ctx context.Context, c *sql.Conn, key string) (bool, error) {
	var n int
	err := c.QueryRowContext(ctx, "SELECT count(*) FROM operation_receipts WHERE request_key=?", key).Scan(&n)
	return n > 0, err
}
func eventReceipt(ctx context.Context, c *sql.Conn, market string, revision int, actor, event, payload, key string, t time.Time) error {
	if _, err := c.ExecContext(ctx, "INSERT INTO market_events(market_id,revision,actor_id,event_type,payload,request_key,created_at) VALUES(?,?,?,?,?,?,?)", market, revision, actor, event, payload, key, now(t)); err != nil {
		return err
	}
	_, err := c.ExecContext(ctx, "INSERT INTO operation_receipts(request_key,operation,resource_id,created_at) VALUES(?,?,?,?)", key, event, market, now(t))
	return err
}

func (s *Store) ConfirmMarket(ctx context.Context, r domain.ConfirmMarketRequest) (out []domain.Settlement, err error) {
	if r.GuildID == "" || r.MarketID == "" || r.ActorID == "" || r.RequestKey == "" || r.Now.IsZero() {
		return nil, errors.New("invalid confirmation")
	}
	err = s.WithImmediateTx(ctx, func(c *sql.Conn) error {
		if yes, e := receipt(ctx, c, r.RequestKey); e != nil {
			return e
		} else if yes {
			return s.settlements(ctx, c, r.MarketID, &out)
		}
		var winner, resolver string
		var rev int
		e := c.QueryRowContext(ctx, "SELECT winning_side,resolved_by,revision FROM markets WHERE id=? AND guild_id=? AND state=?", r.MarketID, r.GuildID, domain.MarketPendingConfirmation).Scan(&winner, &resolver, &rev)
		if errors.Is(e, sql.ErrNoRows) {
			return domain.ErrConflict
		}
		if e != nil {
			return e
		}
		if resolver == r.ActorID {
			return domain.ErrConflict
		}
		rows, e := c.QueryContext(ctx, "SELECT id,user_id,side,stake FROM bets WHERE market_id=?", r.MarketID)
		if e != nil {
			return e
		}
		defer rows.Close()
		type b struct {
			id      int64
			u, side string
			s       int64
		}
		all := []b{}
		var wp, lp int64
		ws := []int64{}
		for rows.Next() {
			var x b
			if e = rows.Scan(&x.id, &x.u, &x.side, &x.s); e != nil {
				return e
			}
			all = append(all, x)
			if x.side == winner {
				wp += x.s
				ws = append(ws, x.s)
			} else {
				lp += x.s
			}
		}
		if e = rows.Err(); e != nil {
			return e
		}
		var pool int64
		e = c.QueryRowContext(ctx, "SELECT balance FROM coin_accounts WHERE guild_id=? AND user_id='_market_pool'", r.GuildID).Scan(&pool)
		if errors.Is(e, sql.ErrNoRows) {
			pool = 0
		} else if e != nil {
			return e
		}
		a := domain.LegacyAudit(lp, pool, ws, wp)
		for _, x := range all {
			won := x.side == winner
			pay, profit := int64(0), int64(0)
			status := "lost"
			if won {
				profit, _ = domain.LegacyProfit(x.s, wp, lp)
				pay = x.s + profit
				status = "won"
				if _, e = s.creditConn(ctx, c, domain.CreditRequest{GuildID: r.GuildID, UserID: x.u, Amount: pay, Kind: domain.EntryBetPayout, Reference: r.MarketID + ":" + x.u, RequestKey: r.RequestKey + ":" + x.u, Now: r.Now}); e != nil {
					return e
				}
			}
			if _, e = c.ExecContext(ctx, "UPDATE bets SET status=?,winnings=?,updated_at=? WHERE id=?", status, profit, now(r.Now), x.id); e != nil {
				return e
			}
			if _, e = c.ExecContext(ctx, "INSERT INTO settlement_lines(market_id,user_id,stake,payout,profit,won,created_at) VALUES(?,?,?,?,?,?,?)", r.MarketID, x.u, x.s, pay, profit, boolInt(won), now(r.Now)); e != nil {
				return e
			}
			out = append(out, domain.Settlement{MarketID: r.MarketID, UserID: x.u, Stake: x.s, Payout: pay, Won: won})
		}
		if a.PoolDelta != 0 {
			if _, e = s.creditConn(ctx, c, domain.CreditRequest{GuildID: r.GuildID, UserID: "_market_pool", Amount: a.PoolDelta, Kind: domain.EntryKind("market_pool"), Reference: r.MarketID, RequestKey: r.RequestKey + ":pool", Now: r.Now}); e != nil {
				return e
			}
		}
		if _, e = c.ExecContext(ctx, "INSERT INTO settlement_aggregates(market_id,resolver_id,confirmer_id,algorithm,winning_pool,losing_pool,capped_profit,profit,pot_surplus,topup,pool_draw,minted,pool_delta,created_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?)", r.MarketID, resolver, r.ActorID, "legacy-v1", wp, lp, a.CappedProfit, a.Profit, a.PotSurplus, a.Topup, a.PoolDraw, a.Minted, a.PoolDelta, now(r.Now)); e != nil {
			return e
		}
		rev++
		if _, e = c.ExecContext(ctx, "UPDATE markets SET state=?,confirmed_by=?,confirmed_at=?,revision=? WHERE id=?", domain.MarketResolved, r.ActorID, now(r.Now), rev, r.MarketID); e != nil {
			return e
		}
		return eventReceipt(ctx, c, r.MarketID, rev, r.ActorID, "confirmed", "", r.RequestKey, r.Now)
	})
	return out, err
}
func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
func (s *Store) settlements(ctx context.Context, c *sql.Conn, market string, out *[]domain.Settlement) error {
	rows, err := c.QueryContext(ctx, "SELECT market_id,user_id,stake,payout,won FROM settlement_lines WHERE market_id=? ORDER BY user_id", market)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var x domain.Settlement
		var won int
		if err = rows.Scan(&x.MarketID, &x.UserID, &x.Stake, &x.Payout, &won); err != nil {
			return err
		}
		x.Won = won == 1
		*out = append(*out, x)
	}
	return rows.Err()
}
func (s *Store) CancelMarket(ctx context.Context, r domain.CancelMarketRequest) error {
	if r.GuildID == "" || r.MarketID == "" || r.ActorID == "" || r.RequestKey == "" || r.Now.IsZero() {
		return errors.New("invalid cancellation")
	}
	return s.WithImmediateTx(ctx, func(c *sql.Conn) error {
		if yes, e := receipt(ctx, c, r.RequestKey); e != nil {
			return e
		} else if yes {
			return nil
		}
		if r.NextGameState != "" {
			if r.NextGameState != domain.NextGameExpired && r.NextGameState != domain.NextGameCanceled {
				return errors.New("invalid next-game cancellation state")
			}
			var state string
			if err := c.QueryRowContext(ctx, "SELECT state FROM next_game_markets WHERE market_id=?", r.MarketID).Scan(&state); err != nil {
				return err
			}
			if state != domain.NextGameWaiting {
				return domain.ErrConflict
			}
		}
		var rev int
		e := c.QueryRowContext(ctx, "SELECT revision FROM markets WHERE id=? AND guild_id=? AND state IN ('open','locked','pending_confirmation')", r.MarketID, r.GuildID).Scan(&rev)
		if errors.Is(e, sql.ErrNoRows) {
			return domain.ErrConflict
		}
		if e != nil {
			return e
		}
		type escrowed struct {
			id, stake int64
			user      string
		}
		rows, e := c.QueryContext(ctx, "SELECT id,user_id,stake FROM bets WHERE market_id=? AND status='escrowed'", r.MarketID)
		if e != nil {
			return e
		}
		// Collect before refunding: updating `bets` while its own cursor is open
		// leaves the remaining rows undefined.
		refunds := []escrowed{}
		for rows.Next() {
			var x escrowed
			if e = rows.Scan(&x.id, &x.user, &x.stake); e != nil {
				rows.Close()
				return e
			}
			refunds = append(refunds, x)
		}
		if e = rows.Err(); e != nil {
			rows.Close()
			return e
		}
		if e = rows.Close(); e != nil {
			return e
		}
		for _, x := range refunds {
			if _, e = s.creditConn(ctx, c, domain.CreditRequest{GuildID: r.GuildID, UserID: x.user, Amount: x.stake, Kind: domain.EntryBetRefund, Reference: r.MarketID + ":" + x.user, RequestKey: r.RequestKey + ":" + x.user, Now: r.Now}); e != nil {
				return e
			}
			if _, e = c.ExecContext(ctx, "UPDATE bets SET status='refunded',updated_at=? WHERE id=?", now(r.Now), x.id); e != nil {
				return e
			}
		}
		rev++
		if _, e = c.ExecContext(ctx, "UPDATE markets SET state=?,revision=? WHERE id=?", domain.MarketCanceled, rev, r.MarketID); e != nil {
			return e
		}
		state := r.NextGameState
		if state == "" {
			state = domain.NextGameCanceled
		}
		if _, e = c.ExecContext(ctx, "UPDATE next_game_markets SET state=?,updated_at=? WHERE market_id=? AND state='waiting'", state, now(r.Now), r.MarketID); e != nil {
			return e
		}
		return eventReceipt(ctx, c, r.MarketID, rev, r.ActorID, "canceled", "", r.RequestKey, r.Now)
	})
}

// MarketTotals reports staked coins per side and how many members are in.
// Board rendering and payout previews both read it, so it stays a single
// aggregate query rather than a scan of individual bets.
func (s *Store) MarketTotals(ctx context.Context, marketID string) (win, lose int64, bettors int, err error) {
	err = s.db.QueryRowContext(ctx, `
SELECT coalesce(sum(CASE WHEN side='win' THEN stake ELSE 0 END),0),
       coalesce(sum(CASE WHEN side='lose' THEN stake ELSE 0 END),0),
       count(*)
FROM bets WHERE market_id=? AND status IN ('escrowed','won','lost','refunded')`, marketID).Scan(&win, &lose, &bettors)
	return win, lose, bettors, err
}

// MarketBettors returns each active or settled stake in placement order. A
// board can therefore show who backed a market without exposing refunded bets.
func (s *Store) MarketBettors(ctx context.Context, marketID string) ([]domain.MarketBettor, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT b.user_id, coalesce(nullif(gm.display_name,''), b.user_id), b.side, b.stake
FROM bets b
JOIN markets m ON m.id=b.market_id
LEFT JOIN guild_members gm ON gm.guild_id=m.guild_id AND gm.user_id=b.user_id
WHERE b.market_id=? AND b.status IN ('escrowed','won','lost')
ORDER BY b.stake DESC, b.created_at, b.id`, marketID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	betters := []domain.MarketBettor{}
	for rows.Next() {
		var bettor domain.MarketBettor
		if err := rows.Scan(&bettor.UserID, &bettor.DisplayName, &bettor.Side, &bettor.Stake); err != nil {
			return nil, err
		}
		betters = append(betters, bettor)
	}
	return betters, rows.Err()
}

// MarketPayouts returns the successful settlement amounts for a resolved
// board, in largest-payout order.
func (s *Store) MarketPayouts(ctx context.Context, marketID string) ([]domain.MarketPayout, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT l.user_id, coalesce(nullif(gm.display_name,''), l.user_id), l.payout
FROM settlement_lines l
JOIN markets m ON m.id=l.market_id
LEFT JOIN guild_members gm ON gm.guild_id=m.guild_id AND gm.user_id=l.user_id
WHERE l.market_id=? AND l.payout > 0
ORDER BY l.payout DESC, l.user_id`, marketID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	payouts := []domain.MarketPayout{}
	for rows.Next() {
		var payout domain.MarketPayout
		if err := rows.Scan(&payout.UserID, &payout.DisplayName, &payout.Payout); err != nil {
			return nil, err
		}
		payouts = append(payouts, payout)
	}
	return payouts, rows.Err()
}
func (s *Store) MarketSummaries(ctx context.Context, guildID string, limit int) ([]domain.MarketSummary, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.db.QueryContext(ctx, "SELECT id,title,state,coalesce(confirmed_at,resolved_at,created_at) FROM markets WHERE guild_id=? ORDER BY created_at DESC LIMIT ?", guildID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.MarketSummary{}
	for rows.Next() {
		var x domain.MarketSummary
		var stamp string
		if err = rows.Scan(&x.ID, &x.Title, &x.State, &stamp); err != nil {
			return nil, err
		}
		x.UpdatedAt = parseTime(stamp)
		out = append(out, x)
	}
	return out, rows.Err()
}

// BetRequestAmount recovers the original debit so replaying Max bet never uses a changed balance.
func (s *Store) BetRequestAmount(ctx context.Context, key string) (int64, bool, error) {
	var amount int64
	err := s.db.QueryRowContext(ctx, "SELECT -amount FROM coin_ledger WHERE request_key=?", key+":escrow").Scan(&amount)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	return amount, err == nil, err
}
