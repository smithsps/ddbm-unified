package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/smithsps/ddbm-unified/internal/domain"
)

func (s *Store) ClaimMarketProjection(ctx context.Context, p domain.MarketProjection, at time.Time) error {
	if p.MarketID == "" || p.ChannelID == "" || p.Nonce == "" {
		return errors.New("projection needs market, channel, nonce")
	}
	_, err := s.db.ExecContext(ctx, "INSERT INTO discord_market_messages(market_id,channel_id,nonce,desired_revision,applied_revision,status,last_error,attempt,next_retry_at,updated_at) VALUES(?,?,?,?,?,'pending','',0,NULL,?) ON CONFLICT(market_id) DO UPDATE SET channel_id=excluded.channel_id,nonce=excluded.nonce,desired_revision=max(discord_market_messages.desired_revision,excluded.desired_revision),updated_at=excluded.updated_at", p.MarketID, p.ChannelID, p.Nonce, p.DesiredRevision, p.AppliedRevision, now(at))
	return err
}
func (s *Store) GetMarketProjection(ctx context.Context, marketID string) (p domain.MarketProjection, err error) {
	var retry sql.NullString
	var msg sql.NullString
	err = s.db.QueryRowContext(ctx, "SELECT market_id,channel_id,message_id,nonce,status,last_error,desired_revision,applied_revision,attempt,next_retry_at FROM discord_market_messages WHERE market_id=?", marketID).Scan(&p.MarketID, &p.ChannelID, &msg, &p.Nonce, &p.Status, &p.LastError, &p.DesiredRevision, &p.AppliedRevision, &p.Attempt, &retry)
	if errors.Is(err, sql.ErrNoRows) {
		return p, domain.ErrNotFound
	}
	p.MessageID = msg.String
	p.NextRetryAt = parseTime(retry.String)
	return p, err
}
func (s *Store) UpdateMarketProjection(ctx context.Context, p domain.MarketProjection, at time.Time) error {
	_, err := s.db.ExecContext(ctx, "UPDATE discord_market_messages SET message_id=?,status=?,last_error=?,applied_revision=?,attempt=?,next_retry_at=?,updated_at=? WHERE market_id=? AND nonce=? AND status!='folded'", nullable(p.MessageID), p.Status, p.LastError, p.AppliedRevision, p.Attempt, nullTime(p.NextRetryAt), now(at), p.MarketID, p.Nonce)
	return err
}

// PendingProjections returns board projections whose Discord message is either
// missing or behind the market's current revision, skipping ones in backoff.
// The market revision is authoritative, so a state change never has to
// remember to bump the projection row.
func (s *Store) PendingProjections(ctx context.Context, guildID string, at time.Time, limit int) ([]domain.MarketProjection, error) {
	if limit <= 0 {
		limit = 25
	}
	rows, err := s.db.QueryContext(ctx, `
SELECT p.market_id,p.channel_id,coalesce(p.message_id,''),p.nonce,p.status,p.last_error,m.revision,p.applied_revision,p.attempt
FROM discord_market_messages p JOIN markets m ON m.id=p.market_id
WHERE m.guild_id=? AND p.status!='folded' AND (p.message_id IS NULL OR p.applied_revision<m.revision OR p.status IN ('pending','error'))
  AND (p.next_retry_at IS NULL OR p.next_retry_at<=?)
ORDER BY p.updated_at LIMIT ?`, guildID, now(at), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.MarketProjection{}
	for rows.Next() {
		var p domain.MarketProjection
		if err = rows.Scan(&p.MarketID, &p.ChannelID, &p.MessageID, &p.Nonce, &p.Status, &p.LastError, &p.DesiredRevision, &p.AppliedRevision, &p.Attempt); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// TouchProjection marks a board dirty without changing the market. A bet does
// not bump the market revision, so this is what makes a failed board refresh
// get retried by the reconciliation pass.
func (s *Store) TouchProjection(ctx context.Context, marketID string, at time.Time) error {
	_, err := s.db.ExecContext(ctx, "UPDATE discord_market_messages SET status='pending',updated_at=? WHERE market_id=? AND status='ok'", now(at), marketID)
	return err
}

// ResetProjection forgets the Discord message a market was posted as, so the
// next projection pass posts a fresh board. It is the recovery path for a
// board that was deleted or lost in a channel purge.
func (s *Store) ResetProjection(ctx context.Context, marketID string, at time.Time) error {
	_, err := s.db.ExecContext(ctx, "UPDATE discord_market_messages SET message_id=NULL,applied_revision=0,status='pending',last_error='',attempt=0,next_retry_at=NULL,updated_at=? WHERE market_id=? AND status!='folded'", now(at), marketID)
	return err
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}
