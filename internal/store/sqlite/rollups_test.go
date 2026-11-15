package sqlite

import (
	"context"
	"github.com/smithsps/ddbm-unified/internal/domain"
	"testing"
)

func TestMarketsFinishedBeforeTheUpgradeAreNotFolded(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	openMarket(t, s, "old")
	if err := s.ClaimMarketProjection(ctx, domain.MarketProjection{MarketID: "old", ChannelID: "channel", Nonce: "nonce", DesiredRevision: 1}, at(12)); err != nil {
		t.Fatal(err)
	}
	if err := s.CancelMarket(ctx, domain.CancelMarketRequest{GuildID: guild, MarketID: "old", ActorID: "owner", RequestKey: "cancel:old", Now: at(12)}); err != nil {
		t.Fatal(err)
	}
	// Simulate the schema immediately before the new migration.
	for _, q := range []string{"DROP TABLE next_game_markets", "DROP TABLE market_pings", "DROP TABLE market_rollup_entries", "DROP TABLE market_rollups", "DELETE FROM schema_migrations WHERE version='009_gamble_channel.sql'"} {
		if _, err := s.db.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	p, err := s.GetMarketProjection(ctx, "old")
	if err != nil || p.Status != "folded" {
		t.Fatal(p, err)
	}
	ids, err := s.FoldableMarkets(ctx, guild, 25)
	if err != nil || len(ids) != 0 {
		t.Fatal(ids, err)
	}
}
