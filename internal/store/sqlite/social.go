package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/smithsps/ddbm-unified/internal/domain"
)

// BettingAlert is one member's opt-in to the betting alert role. It expires at
// the next economy-day boundary; RoleApplied says whether the Discord role has
// actually been granted, so a failed REST call is retried rather than lost.
type BettingAlert struct {
	GuildID     string
	UserID      string
	ExpiresAt   time.Time
	RoleApplied bool
}

// EnableBettingAlert opts a member in until expiresAt, extending an existing
// subscription. RoleApplied is deliberately preserved: re-running /bet alerts
// on should not cause the role to be granted a second time.
func (s *Store) EnableBettingAlert(ctx context.Context, guildID, userID string, expiresAt, at time.Time) error {
	if guildID == "" || userID == "" || expiresAt.IsZero() {
		return errors.New("a betting alert needs a guild, user, and expiry")
	}
	stamp := now(at)
	return s.WithImmediateTx(ctx, func(c *sql.Conn) error {
		_, err := c.ExecContext(ctx, `
INSERT INTO betting_alerts(guild_id,user_id,expires_at,created_at,updated_at) VALUES(?,?,?,?,?)
ON CONFLICT(guild_id,user_id) DO UPDATE SET expires_at=excluded.expires_at,updated_at=excluded.updated_at`,
			guildID, userID, now(expiresAt), stamp, stamp)
		return err
	})
}

// DisableBettingAlert removes a subscription and reports whether one existed,
// which is what lets the caller answer "you were not subscribed".
func (s *Store) DisableBettingAlert(ctx context.Context, guildID, userID string) (bool, error) {
	removed := false
	err := s.WithImmediateTx(ctx, func(c *sql.Conn) error {
		res, err := c.ExecContext(ctx, "DELETE FROM betting_alerts WHERE guild_id=? AND user_id=?", guildID, userID)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		removed = n > 0
		return err
	})
	return removed, err
}

func (s *Store) MarkAlertRoleApplied(ctx context.Context, guildID, userID string, applied bool, at time.Time) error {
	_, err := s.db.ExecContext(ctx, "UPDATE betting_alerts SET role_applied=?,updated_at=? WHERE guild_id=? AND user_id=?",
		boolInt(applied), now(at), guildID, userID)
	return err
}

// ActiveAlerts lists members whose subscription has not expired.
func (s *Store) ActiveAlerts(ctx context.Context, guildID string, at time.Time) ([]BettingAlert, error) {
	return s.alerts(ctx, "expires_at>?", guildID, at)
}

// ExpiredAlerts lists lapsed subscriptions. Callers remove the Discord role
// first and delete the row only once that succeeds.
func (s *Store) ExpiredAlerts(ctx context.Context, guildID string, at time.Time) ([]BettingAlert, error) {
	return s.alerts(ctx, "expires_at<=?", guildID, at)
}

func (s *Store) alerts(ctx context.Context, predicate, guildID string, at time.Time) ([]BettingAlert, error) {
	rows, err := s.db.QueryContext(ctx,
		"SELECT guild_id,user_id,expires_at,role_applied FROM betting_alerts WHERE guild_id=? AND "+predicate+" ORDER BY user_id",
		guildID, now(at))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []BettingAlert{}
	for rows.Next() {
		var a BettingAlert
		var expires string
		var applied int
		if err := rows.Scan(&a.GuildID, &a.UserID, &expires, &applied); err != nil {
			return nil, err
		}
		a.ExpiresAt, a.RoleApplied = parseTime(expires), applied == 1
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *Store) AlertSubscribed(ctx context.Context, guildID, userID string, at time.Time) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx,
		"SELECT count(*) FROM betting_alerts WHERE guild_id=? AND user_id=? AND expires_at>?", guildID, userID, now(at)).Scan(&n)
	return n > 0, err
}

// ------------------------------------------------------------- records ---

// RecordHolder is the persisted winner of one betting record. A holder that no
// longer qualifies is kept with Active=false until its Discord role has been
// removed, which RoleUserID tracks.
type RecordHolder struct {
	GuildID    string
	Record     string
	UserID     string
	Metric     int64
	Details    string
	Active     bool
	RoleUserID string
}

// RecordPicks returns every settled pick eligible for the betting records,
// newest first. A market's Riot game end time orders it when known, because
// settlement can lag the game by minutes.
func (s *Store) RecordPicks(ctx context.Context, guildID string) ([]domain.RecordPick, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT l.user_id, l.market_id, l.won, l.stake, CASE WHEN l.won=1 THEN l.profit ELSE -l.stake END
FROM settlement_lines l
JOIN markets m ON m.id=l.market_id
JOIN riot_markets r ON r.market_id=l.market_id
WHERE m.guild_id=? AND m.state='resolved' AND m.resolved_by='riot' AND r.match_id<>''
ORDER BY coalesce(r.game_ended_at, m.resolved_at) DESC, l.market_id DESC`, guildID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.RecordPick{}
	for rows.Next() {
		var p domain.RecordPick
		var won int
		if err := rows.Scan(&p.UserID, &p.MarketID, &won, &p.Stake, &p.Profit); err != nil {
			return nil, err
		}
		p.Won = won == 1
		out = append(out, p)
	}
	return out, rows.Err()
}

// ListRecordHolders returns every persisted record row, including holders that
// are inactive because their Discord role has not been removed yet.
func (s *Store) ListRecordHolders(ctx context.Context, guildID string) ([]RecordHolder, error) {
	rows, err := s.db.QueryContext(ctx,
		"SELECT guild_id,record,user_id,metric,details,active,coalesce(role_user_id,'') FROM betting_records WHERE guild_id=? ORDER BY record", guildID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RecordHolder{}
	for rows.Next() {
		var h RecordHolder
		var active int
		if err := rows.Scan(&h.GuildID, &h.Record, &h.UserID, &h.Metric, &h.Details, &active, &h.RoleUserID); err != nil {
			return nil, err
		}
		h.Active = active == 1
		out = append(out, h)
	}
	return out, rows.Err()
}

// UpsertRecordHolder installs the current winner of a record. It never touches
// role_user_id: whether the Discord role has been moved is decided by the
// reconciler after the API calls succeed.
func (s *Store) UpsertRecordHolder(ctx context.Context, h RecordHolder, at time.Time) error {
	if h.GuildID == "" || h.Record == "" || h.UserID == "" {
		return errors.New("a record holder needs a guild, record, and user")
	}
	details := h.Details
	if details == "" {
		details = "{}"
	}
	stamp := now(at)
	return s.WithImmediateTx(ctx, func(c *sql.Conn) error {
		_, err := c.ExecContext(ctx, `
INSERT INTO betting_records(guild_id,record,user_id,metric,details,active,updated_at) VALUES(?,?,?,?,?,1,?)
ON CONFLICT(guild_id,record) DO UPDATE SET user_id=excluded.user_id,metric=excluded.metric,
 details=excluded.details,active=1,updated_at=excluded.updated_at`,
			h.GuildID, h.Record, h.UserID, h.Metric, details, stamp)
		return err
	})
}

// DeactivateRecordHolder marks a record as having no qualifying holder. The
// row survives so the reconciler still knows which role to take away.
func (s *Store) DeactivateRecordHolder(ctx context.Context, guildID, record string, at time.Time) error {
	_, err := s.db.ExecContext(ctx, "UPDATE betting_records SET active=0,updated_at=? WHERE guild_id=? AND record=?",
		now(at), guildID, record)
	return err
}

// MarkRecordRole records who currently holds the record's Discord role. An
// empty userID means nobody does.
func (s *Store) MarkRecordRole(ctx context.Context, guildID, record, userID string, at time.Time) error {
	var value any
	if userID != "" {
		value = userID
	}
	_, err := s.db.ExecContext(ctx, "UPDATE betting_records SET role_user_id=?,updated_at=? WHERE guild_id=? AND record=?",
		value, now(at), guildID, record)
	return err
}
