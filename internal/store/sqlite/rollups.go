package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"time"
	"unicode/utf8"

	"github.com/smithsps/ddbm-unified/internal/domain"
)

func (s *Store) FoldableMarkets(ctx context.Context, guildID string, limit int) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT m.id FROM markets m JOIN discord_market_messages p ON p.market_id=m.id
 WHERE m.guild_id=? AND m.state IN ('resolved','canceled') AND p.status!='folded'
 AND NOT EXISTS(SELECT 1 FROM market_rollup_entries e WHERE e.market_id=m.id)
 ORDER BY coalesce(m.confirmed_at,m.created_at),m.id LIMIT ?`, guildID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (s *Store) AppendRollupEntry(ctx context.Context, e domain.RollupEntry, budget int, nonce string, at time.Time) (part int, err error) {
	err = s.WithImmediateTx(ctx, func(c *sql.Conn) error {
		err := c.QueryRowContext(ctx, "SELECT part FROM market_rollup_entries WHERE market_id=?", e.MarketID).Scan(&part)
		if err == nil {
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		var channel string
		if err := c.QueryRowContext(ctx, "SELECT channel_id FROM discord_market_messages WHERE market_id=?", e.MarketID).Scan(&channel); err != nil {
			return err
		}
		if err := c.QueryRowContext(ctx, "SELECT coalesce(max(part),0) FROM market_rollups WHERE guild_id=? AND day=?", e.GuildID, e.Day).Scan(&part); err != nil {
			return err
		}
		create := part == 0
		if part == 0 {
			part = 1
		}
		var size, count int
		if err := c.QueryRowContext(ctx, "SELECT coalesce(sum(length(text)),0),count(*) FROM market_rollup_entries WHERE guild_id=? AND day=? AND part=?", e.GuildID, e.Day, part).Scan(&size, &count); err != nil {
			return err
		}
		if count > 0 && size+count+utf8.RuneCountInString(e.Text) > budget {
			part++
			create = true
			count = 0
		}
		if create {
			if _, err := c.ExecContext(ctx, "INSERT INTO market_rollups(guild_id,day,part,channel_id,nonce,updated_at) VALUES(?,?,?,?,?,?)", e.GuildID, e.Day, part, channel, nonce, now(at)); err != nil {
				return err
			}
		}
		var revision int
		if err := c.QueryRowContext(ctx, "SELECT revision+1 FROM market_rollups WHERE guild_id=? AND day=? AND part=?", e.GuildID, e.Day, part).Scan(&revision); err != nil {
			return err
		}
		if _, err := c.ExecContext(ctx, "INSERT INTO market_rollup_entries(market_id,guild_id,day,part,position,text,staked,folded_revision,created_at) VALUES(?,?,?,?,?,?,?,?,?)", e.MarketID, e.GuildID, e.Day, part, count+1, e.Text, e.Staked, revision, now(e.CreatedAt)); err != nil {
			return err
		}
		if _, err := c.ExecContext(ctx, "UPDATE market_rollups SET revision=?,status='pending',updated_at=? WHERE guild_id=? AND day=? AND part=?", revision, now(at), e.GuildID, e.Day, part); err != nil {
			return err
		}
		_, err = c.ExecContext(ctx, "UPDATE discord_market_messages SET status='folded',updated_at=? WHERE market_id=?", now(at), e.MarketID)
		return err
	})
	return
}

func (s *Store) PendingRollups(ctx context.Context, guildID string, at time.Time, limit int) ([]domain.RollupProjection, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT guild_id,day,part,channel_id,coalesce(message_id,''),nonce,revision,applied_revision,status,last_error,attempt,coalesce(next_retry_at,'')
 FROM market_rollups WHERE guild_id=? AND (message_id IS NULL OR applied_revision<revision OR status IN ('pending','error')) AND (next_retry_at IS NULL OR next_retry_at<=?) ORDER BY day,part LIMIT ?`, guildID, now(at), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.RollupProjection
	for rows.Next() {
		var p domain.RollupProjection
		var retry string
		if err := rows.Scan(&p.GuildID, &p.Day, &p.Part, &p.ChannelID, &p.MessageID, &p.Nonce, &p.Revision, &p.AppliedRevision, &p.Status, &p.LastError, &p.Attempt, &retry); err != nil {
			return nil, err
		}
		p.NextRetryAt = parseTime(retry)
		out = append(out, p)
	}
	return out, rows.Err()
}
func (s *Store) RollupEntries(ctx context.Context, guildID, day string, part int) ([]domain.RollupEntry, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT market_id,guild_id,day,part,position,text,staked,folded_revision,created_at FROM market_rollup_entries WHERE guild_id=? AND day=? AND part=? ORDER BY position", guildID, day, part)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.RollupEntry
	for rows.Next() {
		var e domain.RollupEntry
		var stamp string
		if err := rows.Scan(&e.MarketID, &e.GuildID, &e.Day, &e.Part, &e.Position, &e.Text, &e.Staked, &e.FoldedRevision, &stamp); err != nil {
			return nil, err
		}
		e.CreatedAt = parseTime(stamp)
		out = append(out, e)
	}
	return out, rows.Err()
}
func (s *Store) UpdateRollupProjection(ctx context.Context, p domain.RollupProjection, at time.Time) error {
	_, err := s.db.ExecContext(ctx, "UPDATE market_rollups SET message_id=?,applied_revision=?,status=?,last_error=?,attempt=?,next_retry_at=?,updated_at=? WHERE guild_id=? AND day=? AND part=? AND nonce=?", nullable(p.MessageID), p.AppliedRevision, p.Status, p.LastError, p.Attempt, nullTime(p.NextRetryAt), now(at), p.GuildID, p.Day, p.Part, p.Nonce)
	return err
}
func (s *Store) ResetRollupProjection(ctx context.Context, guildID, day string, part int, at time.Time) error {
	_, err := s.db.ExecContext(ctx, "UPDATE market_rollups SET message_id=NULL,applied_revision=0,status='pending',last_error='',attempt=0,next_retry_at=NULL,updated_at=? WHERE guild_id=? AND day=? AND part=?", now(at), guildID, day, part)
	return err
}
func (s *Store) RollupEntriesAwaitingRemoval(ctx context.Context, guildID string) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT e.market_id FROM market_rollup_entries e JOIN market_rollups r USING(guild_id,day,part)
 WHERE e.guild_id=? AND e.board_removed=0 AND r.message_id IS NOT NULL AND r.applied_revision>=e.folded_revision ORDER BY e.day,e.part,e.position`, guildID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}
func (s *Store) MarkBoardRemoved(ctx context.Context, marketID string) error {
	_, err := s.db.ExecContext(ctx, "UPDATE market_rollup_entries SET board_removed=1 WHERE market_id=?", marketID)
	return err
}
func (s *Store) RecordMarketPing(ctx context.Context, marketID, channelID, messageID string, at time.Time) error {
	_, err := s.db.ExecContext(ctx, "INSERT INTO market_pings(market_id,channel_id,message_id,created_at) VALUES(?,?,?,?) ON CONFLICT DO NOTHING", marketID, channelID, messageID, now(at))
	return err
}
func (s *Store) MarketPings(ctx context.Context, marketID string) ([]domain.MarketPing, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT channel_id,message_id FROM market_pings WHERE market_id=?", marketID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.MarketPing
	for rows.Next() {
		var p domain.MarketPing
		if err := rows.Scan(&p.ChannelID, &p.MessageID); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}
func (s *Store) DeleteMarketPings(ctx context.Context, marketID string) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM market_pings WHERE market_id=?", marketID)
	return err
}
