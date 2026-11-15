package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/smithsps/ddbm-unified/internal/domain"
)

func (s *Store) CreateNextGameMarket(ctx context.Context, r domain.CreateMarketRequest, n domain.NextGameMarket) (id string, created bool, err error) {
	if err = r.Market.Valid(); err != nil {
		return
	}
	if r.ActorID == "" || r.RequestKey == "" || r.Now.IsZero() || r.ActorID != r.Market.CreatedBy || n.SubjectUserID == "" || n.SubjectPUUID == "" || n.ExpiresAt.IsZero() || n.GuildID != r.Market.GuildID || n.MarketID != r.Market.ID || r.Market.SubjectID != n.SubjectUserID {
		return "", false, errors.New("invalid next-game market")
	}
	err = s.WithImmediateTx(ctx, func(c *sql.Conn) error {
		// A retried create must keep pointing at its original market even after it binds.
		ok, err := receipt(ctx, c, r.RequestKey)
		if err != nil {
			return err
		}
		if ok {
			return c.QueryRowContext(ctx, "SELECT resource_id FROM operation_receipts WHERE request_key=?", r.RequestKey).Scan(&id)
		}
		err = c.QueryRowContext(ctx, "SELECT market_id FROM next_game_markets WHERE guild_id=? AND subject_user_id=? AND state='waiting'", n.GuildID, n.SubjectUserID).Scan(&id)
		if err == nil {
			_, err = c.ExecContext(ctx, "INSERT INTO operation_receipts(request_key,operation,resource_id,created_at) VALUES(?,'nextgame:existing',?,?)", r.RequestKey, id, now(r.Now))
			return err
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if err := insertMarket(ctx, c, r); err != nil {
			return err
		}
		if _, err := c.ExecContext(ctx, "INSERT INTO next_game_markets(market_id,guild_id,subject_user_id,subject_puuid,subject_name,state,expires_at,created_at,updated_at) VALUES(?,?,?,?,?,'waiting',?,?,?)", r.Market.ID, n.GuildID, n.SubjectUserID, n.SubjectPUUID, n.SubjectName, now(n.ExpiresAt), now(r.Now), now(r.Now)); err != nil {
			return err
		}
		id = r.Market.ID
		created = true
		return eventReceipt(ctx, c, id, 1, r.ActorID, "created", "next game", r.RequestKey, r.Now)
	})
	return
}

const nextGameColumns = "market_id,guild_id,subject_user_id,subject_puuid,subject_name,state,expires_at,created_at"

func scanNextGame(row interface{ Scan(...any) error }) (n domain.NextGameMarket, err error) {
	var expires, created string
	err = row.Scan(&n.MarketID, &n.GuildID, &n.SubjectUserID, &n.SubjectPUUID, &n.SubjectName, &n.State, &expires, &created)
	if errors.Is(err, sql.ErrNoRows) {
		err = domain.ErrNotFound
	}
	n.ExpiresAt = parseTime(expires)
	n.CreatedAt = parseTime(created)
	return
}
func (s *Store) GetNextGameMarket(ctx context.Context, id string) (domain.NextGameMarket, error) {
	return scanNextGame(s.db.QueryRowContext(ctx, "SELECT "+nextGameColumns+" FROM next_game_markets WHERE market_id=?", id))
}
func (s *Store) nextGames(ctx context.Context, query string, args ...any) ([]domain.NextGameMarket, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.NextGameMarket
	for rows.Next() {
		n, err := scanNextGame(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}
func (s *Store) WaitingNextGameMarkets(ctx context.Context, guildID string, users []string) ([]domain.NextGameMarket, error) {
	if len(users) == 0 {
		return nil, nil
	}
	args := []any{guildID}
	for _, u := range users {
		args = append(args, u)
	}
	return s.nextGames(ctx, "SELECT "+nextGameColumns+" FROM next_game_markets WHERE guild_id=? AND state='waiting' AND subject_user_id IN ("+strings.TrimSuffix(strings.Repeat("?,", len(users)), ",")+") ORDER BY created_at,market_id", args...)
}
func (s *Store) ExpiredNextGameMarkets(ctx context.Context, guildID string, at time.Time) ([]domain.NextGameMarket, error) {
	return s.nextGames(ctx, "SELECT "+nextGameColumns+" FROM next_game_markets WHERE guild_id=? AND state='waiting' AND expires_at<=? ORDER BY expires_at,market_id", guildID, now(at))
}
func (s *Store) SetNextGameState(ctx context.Context, id, state string, at time.Time) error {
	_, err := s.db.ExecContext(ctx, "UPDATE next_game_markets SET state=?,updated_at=? WHERE market_id=?", state, now(at), id)
	return err
}
func (s *Store) BindNextGameMarket(ctx context.Context, id, title string, locksAt time.Time, riot domain.RiotMarket, subjects []domain.RiotSubject, participants []domain.RiotParticipant, actor, key string, at time.Time) error {
	if key == "" || actor == "" || at.IsZero() || riot.GameID == "" || riot.MatchID == "" || riot.RegionalRoute == "" || riot.SubjectPUUID == "" {
		return errors.New("invalid next-game binding")
	}
	return s.WithImmediateTx(ctx, func(c *sql.Conn) error {
		ok, err := receipt(ctx, c, key)
		if err != nil {
			return err
		}
		if ok {
			var resource string
			if err := c.QueryRowContext(ctx, "SELECT resource_id FROM operation_receipts WHERE request_key=?", key).Scan(&resource); err != nil {
				return err
			}
			if resource != id {
				return domain.ErrConflict
			}
			return nil
		}
		var existing string
		err = c.QueryRowContext(ctx, "SELECT market_id FROM riot_markets WHERE game_id=?", riot.GameID).Scan(&existing)
		if err == nil {
			return domain.ErrConflict
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		var state, marketState string
		var revision int
		if err := c.QueryRowContext(ctx, "SELECT n.state,m.state,m.revision FROM next_game_markets n JOIN markets m ON m.id=n.market_id WHERE n.market_id=?", id).Scan(&state, &marketState, &revision); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return domain.ErrNotFound
			}
			return err
		}
		if state != domain.NextGameWaiting || marketState != string(domain.MarketOpen) {
			return domain.ErrConflict
		}
		if _, err := c.ExecContext(ctx, "UPDATE markets SET title=?,locks_at=?,revision=revision+1 WHERE id=?", title, nullTime(locksAt), id); err != nil {
			return err
		}
		if err := insertRiotMarket(ctx, c, id, riot, subjects, participants, at); err != nil {
			return err
		}
		if _, err := c.ExecContext(ctx, "UPDATE next_game_markets SET state='bound',updated_at=? WHERE market_id=?", now(at), id); err != nil {
			return err
		}
		return eventReceipt(ctx, c, id, revision+1, actor, "bound", "league", key, at)
	})
}
