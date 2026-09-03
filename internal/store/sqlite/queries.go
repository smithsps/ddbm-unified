package sqlite

import (
	"context"
	"time"

	"github.com/smithsps/ddbm-unified/internal/domain"
)

// MarketTotals reports staked coins per side and how many members are in.
// Board rendering and payout previews both read it, so it stays a single
// aggregate query rather than a scan of individual bets.
func (s *Store) MarketTotals(ctx context.Context, marketID string) (win, lose int64, bettors int, err error) {
	err = s.db.QueryRowContext(ctx, `
SELECT coalesce(sum(CASE WHEN side='win' THEN stake ELSE 0 END),0),
       coalesce(sum(CASE WHEN side='lose' THEN stake ELSE 0 END),0),
       count(*)
FROM bets WHERE market_id=? AND status IN ('escrowed','won','lost')`, marketID).Scan(&win, &lose, &bettors)
	return win, lose, bettors, err
}

// PendingProjections returns board projections whose Discord message is either
// missing or behind the market's current revision, skipping ones in backoff.
// The market revision is authoritative, so a state change never has to
// remember to bump the projection row.
func (s *Store) PendingProjections(ctx context.Context, guildID string, at time.Time, limit int) ([]MarketProjection, error) {
	if limit <= 0 {
		limit = 25
	}
	rows, err := s.db.QueryContext(ctx, `
SELECT p.market_id,p.channel_id,coalesce(p.message_id,''),p.nonce,p.status,p.last_error,m.revision,p.applied_revision,p.attempt
FROM discord_market_messages p JOIN markets m ON m.id=p.market_id
WHERE m.guild_id=? AND (p.message_id IS NULL OR p.applied_revision<m.revision OR p.status IN ('pending','error'))
  AND (p.next_retry_at IS NULL OR p.next_retry_at<=?)
ORDER BY p.updated_at LIMIT ?`, guildID, now(at), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []MarketProjection{}
	for rows.Next() {
		var p MarketProjection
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
	_, err := s.db.ExecContext(ctx, "UPDATE discord_market_messages SET message_id=NULL,applied_revision=0,status='pending',last_error='',attempt=0,next_retry_at=NULL,updated_at=? WHERE market_id=?", now(at), marketID)
	return err
}

// VanityReceived counts the tokens a member has been given, all time.
func (s *Store) VanityReceived(ctx context.Context, guildID, userID string) (map[domain.VanityType]int, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT kind,count(*) FROM vanity_claims WHERE guild_id=? AND recipient_id=? GROUP BY kind", guildID, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[domain.VanityType]int{}
	for rows.Next() {
		var kind string
		var n int
		if err = rows.Scan(&kind, &n); err != nil {
			return nil, err
		}
		out[domain.VanityType(kind)] = n
	}
	return out, rows.Err()
}

// VanityTopRecipients ranks members by tokens received, all time. The giver
// leaderboard is VanityLeaderboard; this one is what members ask for.
func (s *Store) VanityTopRecipients(ctx context.Context, guildID string, kind domain.VanityType, limit int) ([]VanityLeader, error) {
	if limit <= 0 {
		limit = 10
	}
	rows, err := s.db.QueryContext(ctx, "SELECT recipient_id,count(*) FROM vanity_claims WHERE guild_id=? AND kind=? GROUP BY recipient_id ORDER BY count(*) DESC,recipient_id LIMIT ?", guildID, kind, limit)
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

// MarketSummary is the admin listing projection.
type MarketSummary struct {
	ID, Title, State string
	UpdatedAt        time.Time
}

func (s *Store) MarketSummaries(ctx context.Context, guildID string, limit int) ([]MarketSummary, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.db.QueryContext(ctx, "SELECT id,title,state,coalesce(confirmed_at,resolved_at,created_at) FROM markets WHERE guild_id=? ORDER BY created_at DESC LIMIT ?", guildID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []MarketSummary{}
	for rows.Next() {
		var x MarketSummary
		var stamp string
		if err = rows.Scan(&x.ID, &x.Title, &x.State, &stamp); err != nil {
			return nil, err
		}
		x.UpdatedAt = parseTime(stamp)
		out = append(out, x)
	}
	return out, rows.Err()
}

// CheckSchema backs /healthz: the database is only ready when the connection
// works and migrations have been applied.
func (s *Store) CheckSchema(ctx context.Context) error {
	var n int
	if err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM schema_migrations").Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	// count(*) always returns a row: an empty market table is healthy.
	return s.db.QueryRowContext(ctx, "SELECT count(*) FROM markets").Scan(&n)
}
