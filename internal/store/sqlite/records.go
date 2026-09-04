package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/smithsps/ddbm-unified/internal/domain"
)

// ------------------------------------------------------------- records ---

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
func (s *Store) ListRecordHolders(ctx context.Context, guildID string) ([]domain.RecordHolder, error) {
	rows, err := s.db.QueryContext(ctx,
		"SELECT guild_id,record,user_id,metric,details,active,coalesce(role_user_id,'') FROM betting_records WHERE guild_id=? ORDER BY record", guildID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.RecordHolder{}
	for rows.Next() {
		var h domain.RecordHolder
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
func (s *Store) UpsertRecordHolder(ctx context.Context, h domain.RecordHolder, at time.Time) error {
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
