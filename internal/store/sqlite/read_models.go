package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

type GuildMember struct {
	GuildID, UserID, DisplayName string
	JoinedAt, UpdatedAt          time.Time
}

func (s *Store) UpsertGuildMember(ctx context.Context, m GuildMember) error {
	if m.GuildID == "" || m.UserID == "" {
		return errors.New("guild and user are required")
	}
	if m.UpdatedAt.IsZero() {
		m.UpdatedAt = time.Now()
	}
	_, err := s.db.ExecContext(ctx, "INSERT INTO guild_members(guild_id,user_id,display_name,joined_at,updated_at) VALUES(?,?,?,?,?) ON CONFLICT(guild_id,user_id) DO UPDATE SET display_name=excluded.display_name,updated_at=excluded.updated_at", m.GuildID, m.UserID, m.DisplayName, nullTime(m.JoinedAt), now(m.UpdatedAt))
	return err
}
func (s *Store) DisplayName(ctx context.Context, guildID, userID string) (string, error) {
	var n string
	err := s.db.QueryRowContext(ctx, "SELECT display_name FROM guild_members WHERE guild_id=? AND user_id=?", guildID, userID).Scan(&n)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return n, err
}
func nullTime(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return now(t)
}

type OperationReceipt struct {
	RequestKey, Operation, ResourceID, Payload string
	CreatedAt                                  time.Time
}

func (s *Store) GetOperationReceipt(ctx context.Context, key string) (OperationReceipt, error) {
	var x OperationReceipt
	var stamp string
	err := s.db.QueryRowContext(ctx, "SELECT request_key,operation,resource_id,payload,created_at FROM operation_receipts WHERE request_key=?", key).Scan(&x.RequestKey, &x.Operation, &x.ResourceID, &x.Payload, &stamp)
	if errors.Is(err, sql.ErrNoRows) {
		return x, ErrNotFound
	}
	x.CreatedAt = parseTime(stamp)
	return x, err
}

type MarketProjection struct {
	MarketID, ChannelID, MessageID, Nonce, Status, LastError string
	DesiredRevision, AppliedRevision, Attempt                int
	NextRetryAt                                              time.Time
}

func (s *Store) ClaimMarketProjection(ctx context.Context, p MarketProjection, at time.Time) error {
	if p.MarketID == "" || p.ChannelID == "" || p.Nonce == "" {
		return errors.New("projection needs market, channel, nonce")
	}
	_, err := s.db.ExecContext(ctx, "INSERT INTO discord_market_messages(market_id,channel_id,nonce,desired_revision,applied_revision,status,last_error,attempt,next_retry_at,updated_at) VALUES(?,?,?,?,?,'pending','',0,NULL,?) ON CONFLICT(market_id) DO UPDATE SET channel_id=excluded.channel_id,nonce=excluded.nonce,desired_revision=max(discord_market_messages.desired_revision,excluded.desired_revision),updated_at=excluded.updated_at", p.MarketID, p.ChannelID, p.Nonce, p.DesiredRevision, p.AppliedRevision, now(at))
	return err
}
func (s *Store) GetMarketProjection(ctx context.Context, marketID string) (p MarketProjection, err error) {
	var retry sql.NullString
	var msg sql.NullString
	err = s.db.QueryRowContext(ctx, "SELECT market_id,channel_id,message_id,nonce,status,last_error,desired_revision,applied_revision,attempt,next_retry_at FROM discord_market_messages WHERE market_id=?", marketID).Scan(&p.MarketID, &p.ChannelID, &msg, &p.Nonce, &p.Status, &p.LastError, &p.DesiredRevision, &p.AppliedRevision, &p.Attempt, &retry)
	if errors.Is(err, sql.ErrNoRows) {
		return p, ErrNotFound
	}
	p.MessageID = msg.String
	p.NextRetryAt = parseTime(retry.String)
	return p, err
}
func (s *Store) UpdateMarketProjection(ctx context.Context, p MarketProjection, at time.Time) error {
	_, err := s.db.ExecContext(ctx, "UPDATE discord_market_messages SET message_id=?,status=?,last_error=?,applied_revision=?,attempt=?,next_retry_at=?,updated_at=? WHERE market_id=? AND nonce=?", nullable(p.MessageID), p.Status, p.LastError, p.AppliedRevision, p.Attempt, nullTime(p.NextRetryAt), now(at), p.MarketID, p.Nonce)
	return err
}
func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}
