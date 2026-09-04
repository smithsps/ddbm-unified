package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/smithsps/ddbm-unified/internal/domain"
)

func (s *Store) UpsertGuildMember(ctx context.Context, m domain.GuildMember) error {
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
		return "", domain.ErrNotFound
	}
	return n, err
}
func nullTime(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return now(t)
}
