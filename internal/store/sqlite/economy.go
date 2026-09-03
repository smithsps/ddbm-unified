package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/smithsps/ddbm-unified/internal/domain"
)

func (s *Store) Balance(ctx context.Context, guildID, userID string) (int64, error) {
	var b int64
	err := s.db.QueryRowContext(ctx, "SELECT balance FROM coin_accounts WHERE guild_id=? AND user_id=?", guildID, userID).Scan(&b)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return b, err
}

func (s *Store) Credit(ctx context.Context, r domain.CreditRequest) (out domain.LedgerEntry, err error) {
	if r.GuildID == "" || r.UserID == "" || r.Amount == 0 || r.Kind == "" || r.Reference == "" || r.RequestKey == "" {
		return out, errors.New("credit requires guild, user, nonzero amount, kind, reference, and request key")
	}
	if r.Now.IsZero() {
		return out, errors.New("credit requires time")
	}
	err = s.WithImmediateTx(ctx, func(c *sql.Conn) error {
		var e error
		out, e = s.creditConn(ctx, c, r)
		return e
	})
	return out, err
}
func (s *Store) creditConn(ctx context.Context, c *sql.Conn, r domain.CreditRequest) (out domain.LedgerEntry, err error) {
	var id int64
	var created string
	e := c.QueryRowContext(ctx, "SELECT id,created_at FROM coin_ledger WHERE request_key=?", r.RequestKey).Scan(&id, &created)
	if e == nil {
		out = domain.LedgerEntry{ID: id, GuildID: r.GuildID, UserID: r.UserID, Amount: r.Amount, Kind: r.Kind, Reference: r.Reference, IdempotencyKey: r.RequestKey, CreatedAt: parseTime(created)}
		return out, nil
	}
	if !errors.Is(e, sql.ErrNoRows) {
		return out, e
	}
	stamp := now(r.Now)
	if _, e = c.ExecContext(ctx, "INSERT INTO coin_accounts(guild_id,user_id,balance,updated_at) VALUES(?,?,0,?) ON CONFLICT(guild_id,user_id) DO NOTHING", r.GuildID, r.UserID, stamp); e != nil {
		return out, e
	}
	res, e := c.ExecContext(ctx, "UPDATE coin_accounts SET balance=balance+?,updated_at=? WHERE guild_id=? AND user_id=? AND balance+?>=0", r.Amount, stamp, r.GuildID, r.UserID, r.Amount)
	if e != nil {
		return out, e
	}
	n, e := res.RowsAffected()
	if e != nil {
		return out, e
	}
	if n == 0 {
		return out, ErrInsufficientFunds
	}
	res, e = c.ExecContext(ctx, "INSERT INTO coin_ledger(guild_id,account,amount,reason,ref,request_key,created_at) VALUES(?,?,?,?,?,?,?)", r.GuildID, r.UserID, r.Amount, r.Kind, r.Reference, r.RequestKey, stamp)
	if e != nil {
		return out, e
	}
	id, e = res.LastInsertId()
	if e != nil {
		return out, e
	}
	out = domain.LedgerEntry{ID: id, GuildID: r.GuildID, UserID: r.UserID, Amount: r.Amount, Kind: r.Kind, Reference: r.Reference, IdempotencyKey: r.RequestKey, CreatedAt: r.Now.UTC()}
	return out, nil
}

func (s *Store) ClaimGrant(ctx context.Context, r domain.GrantRequest) (domain.LedgerEntry, bool, error) {
	amount, err := r.Kind.Amount()
	if err != nil {
		return domain.LedgerEntry{}, false, err
	}
	if r.GuildID == "" || r.UserID == "" || r.RequestKey == "" || r.Now.IsZero() {
		return domain.LedgerEntry{}, false, errors.New("invalid grant request")
	}
	window := r.Now.UTC()
	if r.Kind == domain.GrantDaily {
		window = domain.WindowStart(window, s.resetHour, false)
	}
	ref := fmt.Sprintf("%s:%s", r.UserID, "grant:v1")
	if r.Kind == domain.GrantDaily {
		ref = fmt.Sprintf("%s:daily:%s", r.UserID, now(window))
	}
	e, err := s.Credit(ctx, domain.CreditRequest{GuildID: r.GuildID, UserID: r.UserID, Amount: amount, Kind: domain.EntryKind(map[domain.GrantKind]string{domain.GrantWelcome: "grant", domain.GrantDaily: "daily"}[r.Kind]), Reference: ref, RequestKey: r.RequestKey, Now: r.Now})
	if err == nil {
		return e, true, nil
	}
	// A duplicate window but distinct request means it was previously claimed.
	if contains(err.Error(), "UNIQUE constraint failed: coin_ledger.guild_id, coin_ledger.reason, coin_ledger.ref") {
		return domain.LedgerEntry{}, false, nil
	}
	return domain.LedgerEntry{}, false, err
}

func (s *Store) ClaimVanity(ctx context.Context, r domain.VanityClaimRequest) error {
	if err := r.Valid(); err != nil {
		return err
	}
	if r.Now.IsZero() {
		return errors.New("vanity claim requires time")
	}
	return s.WithImmediateTx(ctx, func(c *sql.Conn) error {
		var got string
		err := c.QueryRowContext(ctx, "SELECT request_key FROM vanity_claims WHERE request_key=?", r.RequestKey).Scan(&got)
		if err == nil {
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		daily, weekly := 0, 0
		d, w := now(domain.WindowStart(r.Now, s.resetHour, false)), now(domain.WindowStart(r.Now, s.resetHour, true))
		if err = c.QueryRowContext(ctx, "SELECT count(*) FROM vanity_claims WHERE guild_id=? AND giver_id=? AND kind=? AND daily_window=?", r.GuildID, r.GiverID, r.Type, d).Scan(&daily); err != nil {
			return err
		}
		if err = c.QueryRowContext(ctx, "SELECT count(*) FROM vanity_claims WHERE guild_id=? AND giver_id=? AND kind=? AND weekly_window=?", r.GuildID, r.GiverID, r.Type, w).Scan(&weekly); err != nil {
			return err
		}
		if !domain.CanClaimVanity(r.Type, daily, weekly) {
			return ErrConflict
		}
		_, err = c.ExecContext(ctx, "INSERT INTO vanity_claims(guild_id,giver_id,recipient_id,kind,request_key,claimed_at,daily_window,weekly_window) VALUES(?,?,?,?,?,?,?,?)", r.GuildID, r.GiverID, r.RecipientID, r.Type, r.RequestKey, now(r.Now), d, w)
		return err
	})
}

func (s *Store) VanityTotals(ctx context.Context, guildID, userID string, kind domain.VanityType, at time.Time) (daily, weekly int, err error) {
	d, w := now(domain.WindowStart(at, s.resetHour, false)), now(domain.WindowStart(at, s.resetHour, true))
	err = s.db.QueryRowContext(ctx, "SELECT count(*) FROM vanity_claims WHERE guild_id=? AND giver_id=? AND kind=? AND daily_window=?", guildID, userID, kind, d).Scan(&daily)
	if err != nil {
		return
	}
	err = s.db.QueryRowContext(ctx, "SELECT count(*) FROM vanity_claims WHERE guild_id=? AND giver_id=? AND kind=? AND weekly_window=?", guildID, userID, kind, w).Scan(&weekly)
	return
}

type VanityLeader struct {
	UserID string
	Claims int
}

func (s *Store) VanityLeaderboard(ctx context.Context, guildID string, kind domain.VanityType, at time.Time, weekly bool, limit int) ([]VanityLeader, error) {
	window := now(domain.WindowStart(at, s.resetHour, weekly))
	field := "daily_window"
	if weekly {
		field = "weekly_window"
	}
	if limit <= 0 {
		limit = 10
	}
	rows, err := s.db.QueryContext(ctx, "SELECT giver_id,count(*) FROM vanity_claims WHERE guild_id=? AND kind=? AND "+field+"=? GROUP BY giver_id ORDER BY count(*) DESC,giver_id LIMIT ?", guildID, kind, window, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []VanityLeader{}
	for rows.Next() {
		var x VanityLeader
		if err = rows.Scan(&x.UserID, &x.Claims); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}
