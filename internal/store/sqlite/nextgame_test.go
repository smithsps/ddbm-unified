package sqlite

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/smithsps/ddbm-unified/internal/domain"
)

func waitingRequest(id, key string) (domain.CreateMarketRequest, domain.NextGameMarket) {
	return domain.CreateMarketRequest{Market: domain.Market{ID: id, GuildID: guild, Title: "Alice's next game", CreatedBy: "owner", SubjectID: "alice", WinLabel: "Win", LoseLabel: "Loss"}, ActorID: "owner", RequestKey: key, Now: at(12)},
		domain.NextGameMarket{MarketID: id, GuildID: guild, SubjectUserID: "alice", SubjectPUUID: "puuid-alice", SubjectName: "Alice", ExpiresAt: at(12).Add(12 * time.Hour)}
}
func TestOnlyOneWaitingNextGameMarketPerPlayer(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	r, n := waitingRequest("first", "first")
	id, created, err := s.CreateNextGameMarket(ctx, r, n)
	if err != nil || id != "first" || !created {
		t.Fatal(id, created, err)
	}
	r, n = waitingRequest("second", "second")
	id, created, err = s.CreateNextGameMarket(ctx, r, n)
	if err != nil || id != "first" || created {
		t.Fatal(id, created, err)
	}
	// The database constraint also protects callers outside this method.
	_, err = s.db.ExecContext(ctx, "INSERT INTO next_game_markets SELECT market_id||'other',guild_id,subject_user_id,subject_puuid,subject_name,state,expires_at,created_at,updated_at FROM next_game_markets")
	if err == nil || !strings.Contains(err.Error(), "UNIQUE constraint failed: next_game_markets.guild_id, next_game_markets.subject_user_id") {
		t.Fatalf("expected waiting-player uniqueness violation: %v", err)
	}
}
func TestBindingToAGameThatAlreadyHasAMarketConflicts(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	r, n := waitingRequest("next", "next")
	if _, _, err := s.CreateNextGameMarket(ctx, r, n); err != nil {
		t.Fatal(err)
	}
	tracked := domain.RiotMarket{GameID: "game", MatchID: "match", RegionalRoute: "americas", SubjectPUUID: "puuid-alice"}
	market := r
	market.Market.ID = "live"
	market.RequestKey = "live"
	if err := s.CreateRiotMarket(ctx, market, tracked, nil, nil); err != nil {
		t.Fatal(err)
	}
	err := s.BindNextGameMarket(ctx, "next", "Will Alice win?", at(13), tracked, nil, nil, "system", "bind", at(12))
	if !errors.Is(err, domain.ErrConflict) {
		t.Fatal(err)
	}
	next, err := s.GetNextGameMarket(ctx, "next")
	if err != nil || next.State != domain.NextGameWaiting {
		t.Fatal(next, err)
	}
}

func TestCancelingAWaitingMarketAllowsAnotherForThePlayer(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	r, n := waitingRequest("first", "first")
	if _, _, err := s.CreateNextGameMarket(ctx, r, n); err != nil {
		t.Fatal(err)
	}
	if err := s.CancelMarket(ctx, domain.CancelMarketRequest{GuildID: guild, MarketID: "first", ActorID: "owner", RequestKey: "cancel", Now: at(12)}); err != nil {
		t.Fatal(err)
	}
	r, n = waitingRequest("second", "second")
	id, created, err := s.CreateNextGameMarket(ctx, r, n)
	if err != nil || !created || id != "second" {
		t.Fatal(id, created, err)
	}
}

func TestRetryOfAnExistingWaitingMarketStillReturnsItAfterItBinds(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	first, n := waitingRequest("first", "first")
	if _, _, err := s.CreateNextGameMarket(ctx, first, n); err != nil {
		t.Fatal(err)
	}
	second, n := waitingRequest("second", "second")
	if _, _, err := s.CreateNextGameMarket(ctx, second, n); err != nil {
		t.Fatal(err)
	}
	tracked := domain.RiotMarket{GameID: "game", MatchID: "match", RegionalRoute: "americas", SubjectPUUID: "puuid-alice"}
	if err := s.BindNextGameMarket(ctx, "first", "Live", at(13), tracked, nil, nil, "system", "bind", at(12)); err != nil {
		t.Fatal(err)
	}
	id, created, err := s.CreateNextGameMarket(ctx, second, n)
	if err != nil || created || id != "first" {
		t.Fatal(id, created, err)
	}
}
func TestExpiryCannotCancelAMarketThatHasAlreadyBound(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	r, n := waitingRequest("next", "next")
	if _, _, err := s.CreateNextGameMarket(ctx, r, n); err != nil {
		t.Fatal(err)
	}
	tracked := domain.RiotMarket{GameID: "game", MatchID: "match", RegionalRoute: "americas", SubjectPUUID: "puuid-alice"}
	if err := s.BindNextGameMarket(ctx, "next", "Live", at(13), tracked, nil, nil, "system", "bind", at(12)); err != nil {
		t.Fatal(err)
	}
	err := s.CancelMarket(ctx, domain.CancelMarketRequest{GuildID: guild, MarketID: "next", ActorID: "system", RequestKey: "expire", Now: at(13), NextGameState: domain.NextGameExpired})
	if !errors.Is(err, domain.ErrConflict) {
		t.Fatal(err)
	}
	m, err := s.GetMarket(ctx, guild, "next")
	if err != nil || m.State != domain.MarketOpen {
		t.Fatal(m, err)
	}
}
