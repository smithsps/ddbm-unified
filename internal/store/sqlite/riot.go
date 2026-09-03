package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/smithsps/ddbm-unified/internal/domain"
)

// Riot market polling states. The market's own state stays the authority on
// betting and settlement; this tracks only where the poller is.
const (
	RiotWatching  = "watching"
	RiotAwaiting  = "awaiting_result"
	RiotSettled   = "settled"
	RiotAbandoned = "abandoned"
)

// RiotAccount links a Discord member to one League account.
type RiotAccount struct {
	ID                                  int64
	GuildID, DiscordUserID, DisplayName string
	PUUID, GameName, TagLine            string
	PlatformID, RegionalRoute           string
	AutoWatch                           bool
	SpectatorStatus, LastError          string
	LastCheckedAt, NextPollAt           time.Time
}

// RiotMarket is the polling state for one auto-opened League market.
type RiotMarket struct {
	MarketID, GameID, MatchID      string
	PlatformID, RegionalRoute      string
	SubjectPUUID, State, LastError string
	TrackingMisses                 int
	GameStartedAt, GameEndedAt     time.Time
	NextPollAt, CreatedAt          time.Time
}

// RiotSubject is one linked member playing in a watched game.
type RiotSubject struct {
	PUUID, DiscordUserID, DisplayName, PlatformID string
	TeamID                                        int
}

func (s *Store) UpsertRiotAccount(ctx context.Context, a RiotAccount, at time.Time) error {
	if a.GuildID == "" || a.DiscordUserID == "" || a.PUUID == "" || a.PlatformID == "" || a.RegionalRoute == "" {
		return errors.New("a Riot account needs a guild, member, puuid, platform, and route")
	}
	_, err := s.db.ExecContext(ctx, `
INSERT INTO riot_accounts(guild_id,discord_user_id,display_name,puuid,game_name,tag_line,platform_id,regional_route,auto_watch,created_at,updated_at)
VALUES(?,?,?,?,?,?,?,?,?,?,?)
ON CONFLICT(guild_id,puuid) DO UPDATE SET
 discord_user_id=excluded.discord_user_id,display_name=excluded.display_name,game_name=excluded.game_name,
 tag_line=excluded.tag_line,platform_id=excluded.platform_id,regional_route=excluded.regional_route,
 last_error='',updated_at=excluded.updated_at`,
		a.GuildID, a.DiscordUserID, a.DisplayName, a.PUUID, a.GameName, a.TagLine, a.PlatformID, a.RegionalRoute, boolInt(a.AutoWatch), now(at), now(at))
	return err
}

func (s *Store) ListRiotAccounts(ctx context.Context, guildID string) ([]RiotAccount, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT id,guild_id,discord_user_id,display_name,puuid,game_name,tag_line,platform_id,regional_route,auto_watch,spectator_status,last_error,coalesce(last_checked_at,''),coalesce(next_poll_at,'')
FROM riot_accounts WHERE guild_id=? ORDER BY display_name,game_name,id`, guildID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanRiotAccounts(rows)
}

// DueRiotAccounts returns watched accounts whose next spectator poll is due.
func (s *Store) DueRiotAccounts(ctx context.Context, guildID string, at time.Time, limit int) ([]RiotAccount, error) {
	if limit <= 0 {
		limit = 40
	}
	rows, err := s.db.QueryContext(ctx, `
SELECT id,guild_id,discord_user_id,display_name,puuid,game_name,tag_line,platform_id,regional_route,auto_watch,spectator_status,last_error,coalesce(last_checked_at,''),coalesce(next_poll_at,'')
FROM riot_accounts
WHERE guild_id=? AND auto_watch=1 AND (next_poll_at IS NULL OR next_poll_at<=?)
ORDER BY next_poll_at IS NOT NULL, next_poll_at, id LIMIT ?`, guildID, now(at), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanRiotAccounts(rows)
}

func scanRiotAccounts(rows *sql.Rows) ([]RiotAccount, error) {
	out := []RiotAccount{}
	for rows.Next() {
		var a RiotAccount
		var watch int
		var checked, next string
		if err := rows.Scan(&a.ID, &a.GuildID, &a.DiscordUserID, &a.DisplayName, &a.PUUID, &a.GameName, &a.TagLine, &a.PlatformID, &a.RegionalRoute, &watch, &a.SpectatorStatus, &a.LastError, &checked, &next); err != nil {
			return nil, err
		}
		a.AutoWatch = watch == 1
		a.LastCheckedAt, a.NextPollAt = parseTime(checked), parseTime(next)
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *Store) SetRiotAutoWatch(ctx context.Context, guildID, puuid string, watch bool, at time.Time) error {
	_, err := s.db.ExecContext(ctx, "UPDATE riot_accounts SET auto_watch=?,updated_at=? WHERE guild_id=? AND puuid=?", boolInt(watch), now(at), guildID, puuid)
	return err
}

func (s *Store) DeleteRiotAccount(ctx context.Context, guildID, puuid string) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM riot_accounts WHERE guild_id=? AND puuid=?", guildID, puuid)
	return err
}

// RecordRiotPoll stores the outcome of one spectator poll and when to poll next.
func (s *Store) RecordRiotPoll(ctx context.Context, guildID, puuid, status, failure string, at, next time.Time) error {
	_, err := s.db.ExecContext(ctx, "UPDATE riot_accounts SET spectator_status=?,last_error=?,last_checked_at=?,next_poll_at=?,updated_at=? WHERE guild_id=? AND puuid=?",
		status, failure, now(at), nullTime(next), now(at), guildID, puuid)
	return err
}

// DeferRiotAccount pushes an account's next poll out, for rate limiting.
func (s *Store) DeferRiotAccount(ctx context.Context, guildID, puuid string, until time.Time) error {
	_, err := s.db.ExecContext(ctx, "UPDATE riot_accounts SET next_poll_at=?,updated_at=? WHERE guild_id=? AND puuid=?", now(until), now(until), guildID, puuid)
	return err
}

// CreateRiotMarket opens a market and its Riot tracking row in one
// transaction, so a crash can never leave a market nothing will ever settle.
// It reports ErrConflict when the game already has a market.
func (s *Store) CreateRiotMarket(ctx context.Context, r domain.CreateMarketRequest, riot RiotMarket, subjects []RiotSubject) error {
	if err := r.Market.Valid(); err != nil {
		return err
	}
	if riot.GameID == "" || riot.MatchID == "" || riot.RegionalRoute == "" || riot.SubjectPUUID == "" {
		return errors.New("a Riot market needs a game, match, route, and subject")
	}
	return s.WithImmediateTx(ctx, func(c *sql.Conn) error {
		if ok, err := receipt(ctx, c, r.RequestKey); err != nil {
			return err
		} else if ok {
			return nil
		}
		var existing string
		err := c.QueryRowContext(ctx, "SELECT market_id FROM riot_markets WHERE game_id=?", riot.GameID).Scan(&existing)
		if err == nil {
			return ErrConflict
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if err = insertMarket(ctx, c, r); err != nil {
			return err
		}
		if _, err = c.ExecContext(ctx, `
INSERT INTO riot_markets(market_id,game_id,match_id,platform_id,regional_route,subject_puuid,state,game_started_at,next_poll_at,created_at,updated_at)
VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
			r.Market.ID, riot.GameID, riot.MatchID, riot.PlatformID, riot.RegionalRoute, riot.SubjectPUUID,
			RiotWatching, nullTime(riot.GameStartedAt), nullTime(riot.NextPollAt), now(r.Now), now(r.Now)); err != nil {
			return err
		}
		for _, subject := range subjects {
			if _, err = c.ExecContext(ctx, "INSERT INTO riot_market_subjects(market_id,puuid,discord_user_id,display_name,platform_id,team_id) VALUES(?,?,?,?,?,?)",
				r.Market.ID, subject.PUUID, subject.DiscordUserID, subject.DisplayName, subject.PlatformID, subject.TeamID); err != nil {
				return err
			}
		}
		return eventReceipt(ctx, c, r.Market.ID, 1, r.ActorID, "created", "league", r.RequestKey, r.Now)
	})
}

// DueRiotMarkets returns tracked markets in one polling state whose next poll
// is due.
func (s *Store) DueRiotMarkets(ctx context.Context, state string, at time.Time, limit int) ([]RiotMarket, error) {
	if limit <= 0 {
		limit = 25
	}
	rows, err := s.db.QueryContext(ctx, `
SELECT market_id,game_id,match_id,platform_id,regional_route,subject_puuid,state,tracking_misses,last_error,coalesce(game_started_at,''),coalesce(game_ended_at,''),coalesce(next_poll_at,''),created_at
FROM riot_markets WHERE state=? AND (next_poll_at IS NULL OR next_poll_at<=?)
ORDER BY next_poll_at IS NOT NULL, next_poll_at, market_id LIMIT ?`, state, now(at), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RiotMarket{}
	for rows.Next() {
		var m RiotMarket
		var started, ended, next, created string
		if err = rows.Scan(&m.MarketID, &m.GameID, &m.MatchID, &m.PlatformID, &m.RegionalRoute, &m.SubjectPUUID, &m.State, &m.TrackingMisses, &m.LastError, &started, &ended, &next, &created); err != nil {
			return nil, err
		}
		m.GameStartedAt, m.GameEndedAt = parseTime(started), parseTime(ended)
		m.NextPollAt, m.CreatedAt = parseTime(next), parseTime(created)
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *Store) GetRiotMarket(ctx context.Context, marketID string) (m RiotMarket, err error) {
	var started, ended, next, created string
	err = s.db.QueryRowContext(ctx, `
SELECT market_id,game_id,match_id,platform_id,regional_route,subject_puuid,state,tracking_misses,last_error,coalesce(game_started_at,''),coalesce(game_ended_at,''),coalesce(next_poll_at,''),created_at
FROM riot_markets WHERE market_id=?`, marketID).Scan(&m.MarketID, &m.GameID, &m.MatchID, &m.PlatformID, &m.RegionalRoute, &m.SubjectPUUID, &m.State, &m.TrackingMisses, &m.LastError, &started, &ended, &next, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return m, ErrNotFound
	}
	m.GameStartedAt, m.GameEndedAt = parseTime(started), parseTime(ended)
	m.NextPollAt, m.CreatedAt = parseTime(next), parseTime(created)
	return m, err
}

func (s *Store) RiotMarketSubjects(ctx context.Context, marketID string) ([]RiotSubject, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT puuid,discord_user_id,display_name,platform_id,team_id FROM riot_market_subjects WHERE market_id=? ORDER BY display_name,puuid", marketID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RiotSubject{}
	for rows.Next() {
		var x RiotSubject
		if err = rows.Scan(&x.PUUID, &x.DiscordUserID, &x.DisplayName, &x.PlatformID, &x.TeamID); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// ScheduleRiotPoll sets when a tracked market is next polled, and records why
// the last attempt did not conclude.
func (s *Store) ScheduleRiotPoll(ctx context.Context, marketID string, next time.Time, failure string) error {
	_, err := s.db.ExecContext(ctx, "UPDATE riot_markets SET next_poll_at=?,last_error=?,updated_at=? WHERE market_id=?", nullTime(next), failure, now(next), marketID)
	return err
}

// RecordTrackingPoll stores a spectator tracking result: misses accumulate
// until the poller is confident the game is over.
func (s *Store) RecordTrackingPoll(ctx context.Context, marketID string, misses int, next time.Time) error {
	_, err := s.db.ExecContext(ctx, "UPDATE riot_markets SET tracking_misses=?,next_poll_at=?,last_error='',updated_at=? WHERE market_id=?", misses, nullTime(next), now(next), marketID)
	return err
}

// AdvanceRiotMarket moves the polling state machine forward.
func (s *Store) AdvanceRiotMarket(ctx context.Context, marketID, state string, at time.Time, next time.Time) error {
	switch state {
	case RiotWatching, RiotAwaiting, RiotSettled, RiotAbandoned:
	default:
		return errors.New("unknown Riot market state")
	}
	ended := any(nil)
	if state == RiotAwaiting {
		ended = now(at)
	}
	_, err := s.db.ExecContext(ctx, "UPDATE riot_markets SET state=?,next_poll_at=?,game_ended_at=coalesce(game_ended_at,?),updated_at=? WHERE market_id=?", state, nullTime(next), ended, now(at), marketID)
	return err
}
