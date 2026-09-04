package sqlite

import (
	"context"
	"testing"

	"github.com/smithsps/ddbm-unified/internal/domain"
)

// A record with no qualifying holder keeps its row so the reconciler still
// knows whose Discord role to take away.
func TestDeactivatingARecordKeepsTheRoleTrail(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	holder := domain.RecordHolder{GuildID: guild, Record: "oracle", UserID: "alice", Metric: 9000}
	if err := s.UpsertRecordHolder(ctx, holder, at(9)); err != nil {
		t.Fatalf("upsert: %v", err)
	}
	if err := s.MarkRecordRole(ctx, guild, "oracle", "alice", at(9)); err != nil {
		t.Fatalf("mark role: %v", err)
	}
	if err := s.DeactivateRecordHolder(ctx, guild, "oracle", at(10)); err != nil {
		t.Fatalf("deactivate: %v", err)
	}
	holders, err := s.ListRecordHolders(ctx, guild)
	if err != nil || len(holders) != 1 {
		t.Fatalf("holders = %d (%v), want the row to survive", len(holders), err)
	}
	if holders[0].Active {
		t.Fatal("the record is still active after being deactivated")
	}
	if holders[0].RoleUserID != "alice" {
		t.Fatalf("role trail = %q, want the member who still has the role", holders[0].RoleUserID)
	}
}

func TestUpsertingARecordDoesNotDisturbTheRoleTrail(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	if err := s.UpsertRecordHolder(ctx, domain.RecordHolder{GuildID: guild, Record: "oracle", UserID: "alice"}, at(9)); err != nil {
		t.Fatalf("upsert: %v", err)
	}
	if err := s.MarkRecordRole(ctx, guild, "oracle", "alice", at(9)); err != nil {
		t.Fatalf("mark role: %v", err)
	}
	if err := s.UpsertRecordHolder(ctx, domain.RecordHolder{GuildID: guild, Record: "oracle", UserID: "bob", Metric: 42}, at(10)); err != nil {
		t.Fatalf("re-upsert: %v", err)
	}
	holders, _ := s.ListRecordHolders(ctx, guild)
	if holders[0].UserID != "bob" || holders[0].Metric != 42 {
		t.Fatalf("holder = %+v, want bob", holders[0])
	}
	if holders[0].RoleUserID != "alice" {
		t.Fatalf("role trail = %q, want alice until the role is actually moved", holders[0].RoleUserID)
	}
}
