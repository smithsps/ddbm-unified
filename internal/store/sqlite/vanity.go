package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/smithsps/ddbm-unified/internal/domain"
)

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
			return domain.ErrConflict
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

// VanityGivenTo counts how many tokens of a kind one member has given
// another, all time.
func (s *Store) VanityGivenTo(ctx context.Context, guildID, giverID, recipientID string, kind domain.VanityType) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx,
		"SELECT count(*) FROM vanity_claims WHERE guild_id=? AND giver_id=? AND recipient_id=? AND kind=?",
		guildID, giverID, recipientID, kind).Scan(&n)
	return n, err
}

// VanityTopRecipients ranks members by tokens received, all time.
func (s *Store) VanityTopRecipients(ctx context.Context, guildID string, kind domain.VanityType, limit int) ([]domain.VanityLeaderboardEntry, error) {
	if limit <= 0 {
		limit = 10
	}
	rows, err := s.db.QueryContext(ctx, "SELECT recipient_id,count(*) FROM vanity_claims WHERE guild_id=? AND kind=? GROUP BY recipient_id ORDER BY count(*) DESC,recipient_id LIMIT ?", guildID, kind, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.VanityLeaderboardEntry{}
	for rows.Next() {
		var x domain.VanityLeaderboardEntry
		if err = rows.Scan(&x.UserID, &x.Claims); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}
