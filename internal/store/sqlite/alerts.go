package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/smithsps/ddbm-unified/internal/domain"
)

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
func (s *Store) ActiveAlerts(ctx context.Context, guildID string, at time.Time) ([]domain.BettingAlert, error) {
	return s.alerts(ctx, "expires_at>?", guildID, at)
}

// ExpiredAlerts lists lapsed subscriptions. Callers remove the Discord role
// first and delete the row only once that succeeds.
func (s *Store) ExpiredAlerts(ctx context.Context, guildID string, at time.Time) ([]domain.BettingAlert, error) {
	return s.alerts(ctx, "expires_at<=?", guildID, at)
}

func (s *Store) alerts(ctx context.Context, predicate, guildID string, at time.Time) ([]domain.BettingAlert, error) {
	rows, err := s.db.QueryContext(ctx,
		"SELECT guild_id,user_id,expires_at,role_applied FROM betting_alerts WHERE guild_id=? AND "+predicate+" ORDER BY user_id",
		guildID, now(at))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.BettingAlert{}
	for rows.Next() {
		var a domain.BettingAlert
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
