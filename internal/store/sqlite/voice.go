package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/smithsps/ddbm-unified/internal/domain"
)

func (s *Store) SetVoiceCategory(ctx context.Context, guildID, categoryID string, at time.Time) error {
	return s.WithImmediateTx(ctx, func(c *sql.Conn) error {
		_, err := c.ExecContext(ctx, `INSERT INTO voice_settings(guild_id,category_id,updated_at) VALUES(?,?,?) ON CONFLICT(guild_id) DO UPDATE SET category_id=excluded.category_id,updated_at=excluded.updated_at`, guildID, categoryID, now(at))
		return err
	})
}

func (s *Store) ClearVoiceCategory(ctx context.Context, guildID string) error {
	return s.WithImmediateTx(ctx, func(c *sql.Conn) error {
		_, err := c.ExecContext(ctx, "DELETE FROM voice_settings WHERE guild_id=?", guildID)
		return err
	})
}

func (s *Store) VoiceSettings(ctx context.Context, guildID string) (domain.VoiceSettings, error) {
	var settings domain.VoiceSettings
	err := s.db.QueryRowContext(ctx, "SELECT category_id,hub_channel_id,champion_names FROM voice_settings WHERE guild_id=?", guildID).Scan(&settings.CategoryID, &settings.HubChannelID, &settings.ChampionNames)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.VoiceSettings{}, domain.ErrNotFound
	}
	return settings, err
}

func (s *Store) SetVoiceHub(ctx context.Context, guildID, hubChannelID string, at time.Time) error {
	return s.WithImmediateTx(ctx, func(c *sql.Conn) error {
		res, err := c.ExecContext(ctx, "UPDATE voice_settings SET hub_channel_id=?,updated_at=? WHERE guild_id=?", hubChannelID, now(at), guildID)
		if err != nil {
			return err
		}
		return requireRow(res)
	})
}

func (s *Store) SetVoiceChampionNames(ctx context.Context, guildID string, enabled bool, at time.Time) error {
	return s.WithImmediateTx(ctx, func(c *sql.Conn) error {
		res, err := c.ExecContext(ctx, "UPDATE voice_settings SET champion_names=?,updated_at=? WHERE guild_id=?", enabled, now(at), guildID)
		if err != nil {
			return err
		}
		return requireRow(res)
	})
}

func (s *Store) CreateVoiceRoom(ctx context.Context, r domain.VoiceRoom, at time.Time) error {
	return s.WithImmediateTx(ctx, func(c *sql.Conn) error {
		_, err := c.ExecContext(ctx, "INSERT INTO voice_rooms(channel_id,guild_id,owner_id,empty_sweeps,created_at) VALUES(?,?,?,?,?)", r.ChannelID, r.GuildID, r.OwnerID, r.EmptySweeps, now(at))
		if isUnique(err) {
			return fmt.Errorf("create voice room: %w", domain.ErrConflict)
		}
		return err
	})
}

func scanVoiceRoom(scan func(...any) error) (domain.VoiceRoom, error) {
	var r domain.VoiceRoom
	var stamp string
	err := scan(&r.ChannelID, &r.GuildID, &r.OwnerID, &r.EmptySweeps, &stamp)
	r.CreatedAt = parseTime(stamp)
	return r, err
}

func (s *Store) VoiceRoomByOwner(ctx context.Context, guildID, ownerID string) (domain.VoiceRoom, error) {
	r, err := scanVoiceRoom(s.db.QueryRowContext(ctx, "SELECT channel_id,guild_id,owner_id,empty_sweeps,created_at FROM voice_rooms WHERE guild_id=? AND owner_id=?", guildID, ownerID).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.VoiceRoom{}, domain.ErrNotFound
	}
	return r, err
}

func (s *Store) ListVoiceRooms(ctx context.Context, guildID string) ([]domain.VoiceRoom, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT channel_id,guild_id,owner_id,empty_sweeps,created_at FROM voice_rooms WHERE guild_id=? ORDER BY channel_id", guildID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.VoiceRoom{}
	for rows.Next() {
		r, err := scanVoiceRoom(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) SetVoiceRoomEmptySweeps(ctx context.Context, channelID string, n int) error {
	return s.WithImmediateTx(ctx, func(c *sql.Conn) error {
		res, err := c.ExecContext(ctx, "UPDATE voice_rooms SET empty_sweeps=? WHERE channel_id=?", n, channelID)
		if err != nil {
			return err
		}
		return requireRow(res)
	})
}

func (s *Store) DeleteVoiceRoom(ctx context.Context, channelID string) error {
	return s.WithImmediateTx(ctx, func(c *sql.Conn) error {
		_, err := c.ExecContext(ctx, "DELETE FROM voice_rooms WHERE channel_id=?", channelID)
		return err
	})
}
