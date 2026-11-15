package sqlite

import (
	"context"
	"errors"
	"github.com/smithsps/ddbm-unified/internal/domain"
	"testing"
)

func TestAMemberCanOwnOnlyOneVoiceRoom(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	r := domain.VoiceRoom{ChannelID: "one", GuildID: guild, OwnerID: "alice"}
	if err := s.CreateVoiceRoom(ctx, r, at(9)); err != nil {
		t.Fatal(err)
	}
	r.ChannelID = "two"
	if err := s.CreateVoiceRoom(ctx, r, at(10)); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("second insert: %v", err)
	}
	got, err := s.VoiceRoomByOwner(ctx, guild, "alice")
	if err != nil || got.ChannelID != "one" || !got.CreatedAt.Equal(at(9)) {
		t.Fatalf("room = %#v, %v", got, err)
	}
	r.GuildID = "other"
	if err := s.CreateVoiceRoom(ctx, r, at(10)); err != nil {
		t.Fatal(err)
	}
	rooms, err := s.ListVoiceRooms(ctx, guild)
	if err != nil || len(rooms) != 1 || rooms[0].ChannelID != "one" {
		t.Fatalf("list = %v, %v", rooms, err)
	}
	if err := s.SetVoiceRoomEmptySweeps(ctx, "one", 1); err != nil {
		t.Fatal(err)
	}
	got, err = s.VoiceRoomByOwner(ctx, guild, "alice")
	if err != nil || got.EmptySweeps != 1 {
		t.Fatalf("updated room = %#v, %v", got, err)
	}
	for range 2 {
		if err := s.DeleteVoiceRoom(ctx, "one"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.VoiceRoomByOwner(ctx, guild, "alice"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("deleted lookup: %v", err)
	}
	if err := s.SetVoiceRoomEmptySweeps(ctx, "missing", 1); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("missing update: %v", err)
	}
}

func TestTheVoiceCategoryCanBeSetReplacedAndCleared(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	if _, err := s.VoiceSettings(ctx, guild); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("unset: %v", err)
	}
	for _, id := range []string{"first", "replacement"} {
		if err := s.SetVoiceCategory(ctx, guild, id, at(9)); err != nil {
			t.Fatal(err)
		}
		if got, err := s.VoiceSettings(ctx, guild); err != nil || got.CategoryID != id {
			t.Fatalf("category = %v, %v", got, err)
		}
	}
	if _, err := s.VoiceSettings(ctx, "other"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("other guild: %v", err)
	}
	for range 2 {
		if err := s.ClearVoiceCategory(ctx, guild); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.VoiceSettings(ctx, guild); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("cleared: %v", err)
	}
}

func TestTheVoiceHubNeedsACategoryFirst(t *testing.T) {
	s := newStore(t)
	if err := s.SetVoiceHub(context.Background(), guild, "hub", at(9)); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("set hub: %v", err)
	}
	if err := s.SetVoiceChampionNames(context.Background(), guild, false, at(9)); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("set names: %v", err)
	}
}

func TestChangingTheCategoryKeepsTheHub(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	if err := s.SetVoiceCategory(ctx, guild, "first", at(9)); err != nil {
		t.Fatal(err)
	}
	if err := s.SetVoiceHub(ctx, guild, "hub", at(9)); err != nil {
		t.Fatal(err)
	}
	if err := s.SetVoiceChampionNames(ctx, guild, false, at(9)); err != nil {
		t.Fatal(err)
	}
	if err := s.SetVoiceCategory(ctx, guild, "second", at(10)); err != nil {
		t.Fatal(err)
	}
	got, err := s.VoiceSettings(ctx, guild)
	if err != nil || got != (domain.VoiceSettings{CategoryID: "second", HubChannelID: "hub", ChampionNames: false}) {
		t.Fatalf("settings = %+v, %v", got, err)
	}
}

func TestDisablingClearsTheHub(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	if err := s.SetVoiceCategory(ctx, guild, "category", at(9)); err != nil {
		t.Fatal(err)
	}
	if err := s.SetVoiceHub(ctx, guild, "hub", at(9)); err != nil {
		t.Fatal(err)
	}
	if err := s.ClearVoiceCategory(ctx, guild); err != nil {
		t.Fatal(err)
	}
	if _, err := s.VoiceSettings(ctx, guild); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("settings: %v", err)
	}
	if err := s.SetVoiceCategory(ctx, guild, "new", at(10)); err != nil {
		t.Fatal(err)
	}
	got, err := s.VoiceSettings(ctx, guild)
	if err != nil || got.HubChannelID != "" {
		t.Fatalf("settings = %+v, %v", got, err)
	}
}

func TestChampionNamesDefaultOnAndCanBeSwitchedOff(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	if err := s.SetVoiceCategory(ctx, guild, "category", at(9)); err != nil {
		t.Fatal(err)
	}
	got, err := s.VoiceSettings(ctx, guild)
	if err != nil || !got.ChampionNames {
		t.Fatalf("settings = %+v, %v", got, err)
	}
	for _, enabled := range []bool{false, true} {
		if err := s.SetVoiceChampionNames(ctx, guild, enabled, at(10)); err != nil {
			t.Fatal(err)
		}
		got, err = s.VoiceSettings(ctx, guild)
		if err != nil || got.ChampionNames != enabled {
			t.Fatalf("settings = %+v, %v", got, err)
		}
	}
}
