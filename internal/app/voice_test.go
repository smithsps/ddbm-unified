package app

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/smithsps/ddbm-unified/internal/domain"
	"github.com/smithsps/ddbm-unified/internal/ports"
	"github.com/smithsps/ddbm-unified/internal/store/sqlite"
)

func voiceService(t *testing.T) (*Service, *fakeDiscord, *sqlite.Store, *fakeVoiceStates) {
	t.Helper()
	s, f, store, _ := newService(t, "boss")
	v := &fakeVoiceStates{known: true, counts: map[string]int{}, channels: map[string]string{}}
	s.Voice = v
	s.BotUserID = "bot"
	if err := store.SetVoiceCategory(context.Background(), testGuild, "category", s.now()); err != nil {
		t.Fatal(err)
	}
	return s, f, store, v
}

func createVoice(t *testing.T, s *Service, options map[string]string) {
	t.Helper()
	handle(t, s, command("alice", "room", "create", options))
}

func assertVoiceReply(t *testing.T, f *fakeDiscord, want string) {
	t.Helper()
	if got := f.lastReply(t); got != want {
		t.Fatalf("reply = %q, want %q", got, want)
	}
}

func storedVoice(t *testing.T, s *Service) domain.VoiceRoom {
	t.Helper()
	r, err := s.Store.VoiceRoomByOwner(context.Background(), testGuild, "alice")
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func sweepVoice(t *testing.T, s *Service) {
	t.Helper()
	if err := s.SweepVoiceRooms(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func adminVoiceCommand(sub string, options map[string]string) ports.Interaction {
	in := command("boss", "admin", sub, options)
	in.SubcommandGroup = "voice"
	return in
}

func TestRoomCreateIsInertWithoutAVoiceCategory(t *testing.T) {
	s, f, store, _ := voiceService(t)
	if err := store.ClearVoiceCategory(context.Background(), testGuild); err != nil {
		t.Fatal(err)
	}
	createVoice(t, s, nil)
	assertVoiceReply(t, f, "Voice rooms aren't set up.")
	if len(f.voiceSpecs) != 0 {
		t.Fatal("created a channel")
	}
}

func TestRoomCreateIsUnavailableWithoutTheGateway(t *testing.T) {
	s, f, _, _ := voiceService(t)
	s.Voice = nil
	createVoice(t, s, nil)
	assertVoiceReply(t, f, "Voice rooms aren't available right now.")
	if len(f.voiceSpecs) != 0 {
		t.Fatal("created a channel")
	}
}

func TestRoomCreateMakesARoomInTheConfiguredCategory(t *testing.T) {
	s, f, _, _ := voiceService(t)
	createVoice(t, s, map[string]string{"name": "  Game night  ", "limit": "5"})
	want := ports.VoiceRoomSpec{GuildID: testGuild, ParentID: "category", Name: "Game night", OwnerID: "alice", BotUserID: "bot", UserLimit: 5}
	if len(f.voiceSpecs) != 1 || f.voiceSpecs[0] != want {
		t.Fatalf("specs = %#v", f.voiceSpecs)
	}
	r := storedVoice(t, s)
	if r.ChannelID != "voice-1" || r.GuildID != testGuild || r.OwnerID != "alice" || r.EmptySweeps != 0 || !r.CreatedAt.Equal(s.now()) {
		t.Fatalf("room = %#v", r)
	}
}

func TestRoomCreateRejectsABlankOrOverlongName(t *testing.T) {
	s, f, _, _ := voiceService(t)
	for _, name := range []string{"  ", strings.Repeat("x", 101), strings.Repeat("界", 101)} {
		createVoice(t, s, map[string]string{"name": name})
		assertVoiceReply(t, f, "Use a room name between 1 and 100 characters.")
	}
	if len(f.voiceSpecs) != 0 {
		t.Fatal("created invalid rooms")
	}
}

func TestRoomCreateRejectsALimitOutsideOneToNinetyNine(t *testing.T) {
	s, f, _, _ := voiceService(t)
	for _, limit := range []string{"0", "100", "-1", "1.5", "nope", ""} {
		createVoice(t, s, map[string]string{"name": "Room", "limit": limit})
		assertVoiceReply(t, f, "Use a limit between 1 and 99.")
	}
	if len(f.voiceSpecs) != 0 {
		t.Fatal("created invalid rooms")
	}
}

func TestRoomCreateMovesACreatorWhoIsAlreadyInVoice(t *testing.T) {
	s, f, _, v := voiceService(t)
	v.channels["alice"] = "lobby"
	createVoice(t, s, map[string]string{"name": "Room"})
	assertVoiceReply(t, f, "Created <#voice-1> and moved you in.")
	if len(f.voiceMoves) != 1 || f.voiceMoves[0] != [3]string{testGuild, "alice", "voice-1"} {
		t.Fatalf("moves = %v", f.voiceMoves)
	}
}

func TestRoomCreateLeavesACreatorWhoIsNotInVoiceAlone(t *testing.T) {
	s, f, _, _ := voiceService(t)
	createVoice(t, s, map[string]string{"name": "Room"})
	assertVoiceReply(t, f, "Created <#voice-1>. Empty rooms are cleaned up after a few minutes.")
	if len(f.voiceMoves) != 0 || f.voiceSpecs[0].UserLimit != 0 || len(f.voiceAccess) != 0 {
		t.Fatal("unexpected move, limit, or visibility change")
	}
}

func TestASecondRoomCreateLinksTheExistingRoom(t *testing.T) {
	s, f, _, _ := voiceService(t)
	createVoice(t, s, map[string]string{"name": "Room"})
	createVoice(t, s, map[string]string{"name": "Another"})
	assertVoiceReply(t, f, "You already have a room: <#voice-1>.")
	if len(f.voiceSpecs) != 1 {
		t.Fatal("created a second room")
	}
}

func TestLosingACreateRaceDeletesTheExtraChannel(t *testing.T) {
	s, f, store, _ := voiceService(t)
	f.createVoiceHook = func() {
		if err := store.CreateVoiceRoom(context.Background(), domain.VoiceRoom{ChannelID: "winner", GuildID: testGuild, OwnerID: "alice"}, s.now()); err != nil {
			t.Fatal(err)
		}
	}
	createVoice(t, s, map[string]string{"name": "Room"})
	assertVoiceReply(t, f, "You already have a room: <#winner>.")
	if len(f.voiceDeletes) != 1 || f.voiceDeletes[0] != "voice-1" || storedVoice(t, s).ChannelID != "winner" {
		t.Fatal("race cleanup failed")
	}
}

func TestRoomCreateAppliesTheRequestedVisibility(t *testing.T) {
	for _, mode := range []ports.VoiceAccess{ports.VoiceLocked, ports.VoiceHidden} {
		t.Run(string(mode), func(t *testing.T) {
			s, f, _, _ := voiceService(t)
			createVoice(t, s, map[string]string{"name": "Room", "visibility": string(mode)})
			if len(f.voiceAccess) != 1 || f.voiceAccess[0].mode != mode || f.voiceAccess[0].channel != "voice-1" || f.voiceAccess[0].guild != testGuild {
				t.Fatalf("access = %v", f.voiceAccess)
			}
		})
	}
}

func TestChangingVisibilityWithoutARoomSaysSo(t *testing.T) {
	s, f, _, _ := voiceService(t)
	handle(t, s, command("alice", "room", "visibility", map[string]string{"mode": "hidden"}))
	assertVoiceReply(t, f, "You don't have a room right now.")
}

func TestInviteLetsAMemberIntoTheOwnersRoom(t *testing.T) {
	s, f, _, _ := voiceService(t)
	createVoice(t, s, map[string]string{"name": "Room"})
	handle(t, s, command("alice", "room", "invite", map[string]string{"user": "bob"}))
	assertVoiceReply(t, f, "<@bob> can now see and join <#voice-1>.")
	if len(f.voiceInvites) != 1 || f.voiceInvites[0] != [2]string{"voice-1", "bob"} {
		t.Fatalf("invites = %v", f.voiceInvites)
	}
}

func TestInvitingYourselfIsRejected(t *testing.T) {
	s, f, _, _ := voiceService(t)
	createVoice(t, s, map[string]string{"name": "Room"})
	handle(t, s, command("alice", "room", "invite", map[string]string{"user": "alice"}))
	assertVoiceReply(t, f, "That's you.")
	if len(f.voiceInvites) != 0 {
		t.Fatal("invited self")
	}
}

func TestAnEmptyRoomSurvivesOneSweep(t *testing.T) {
	s, f, _, _ := voiceService(t)
	createVoice(t, s, map[string]string{"name": "Room"})
	sweepVoice(t, s)
	if storedVoice(t, s).EmptySweeps != 1 || len(f.voiceDeletes) != 0 {
		t.Fatal("first sweep deleted room")
	}
}

func TestARoomEmptyForTwoSweepsIsDeleted(t *testing.T) {
	s, f, _, _ := voiceService(t)
	createVoice(t, s, map[string]string{"name": "Room"})
	sweepVoice(t, s)
	sweepVoice(t, s)
	if _, err := s.Store.VoiceRoomByOwner(context.Background(), testGuild, "alice"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("room lookup: %v", err)
	}
	if len(f.voiceDeletes) != 1 || f.voiceDeletes[0] != "voice-1" {
		t.Fatal("channel not deleted")
	}
}

func TestAnOccupiedRoomResetsItsEmptyCount(t *testing.T) {
	s, f, _, v := voiceService(t)
	createVoice(t, s, map[string]string{"name": "Room"})
	sweepVoice(t, s)
	v.counts["voice-1"] = 1
	sweepVoice(t, s)
	if storedVoice(t, s).EmptySweeps != 0 {
		t.Fatal("empty count not reset")
	}
	v.counts["voice-1"] = 0
	sweepVoice(t, s)
	if storedVoice(t, s).EmptySweeps != 1 || len(f.voiceDeletes) != 0 {
		t.Fatal("room did not get a new grace interval")
	}
}

func TestSweepSkipsRoomsWhileVoiceStateIsUnknown(t *testing.T) {
	s, f, _, v := voiceService(t)
	createVoice(t, s, map[string]string{"name": "Room"})
	v.known = false
	sweepVoice(t, s)
	sweepVoice(t, s)
	if storedVoice(t, s).EmptySweeps != 0 || len(f.voiceDeletes) != 0 {
		t.Fatal("unknown counted as empty")
	}
}

func TestARoomAlreadyDeletedInDiscordIsForgotten(t *testing.T) {
	s, f, _, _ := voiceService(t)
	createVoice(t, s, map[string]string{"name": "Room"})
	f.deleteChannelErr = ports.ErrNotFound
	sweepVoice(t, s)
	sweepVoice(t, s)
	if _, err := s.Store.VoiceRoomByOwner(context.Background(), testGuild, "alice"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("lookup: %v", err)
	}
}

func TestAFailedChannelDeleteKeepsTheRoomForTheNextSweep(t *testing.T) {
	s, f, _, _ := voiceService(t)
	createVoice(t, s, map[string]string{"name": "Room"})
	sweepVoice(t, s)
	failure := errors.New("Discord down")
	f.deleteChannelErr = failure
	if err := s.SweepVoiceRooms(context.Background()); !errors.Is(err, failure) {
		t.Fatalf("sweep: %v", err)
	}
	if storedVoice(t, s).EmptySweeps != 1 {
		t.Fatal("lost stored room")
	}
	f.deleteChannelErr = nil
	sweepVoice(t, s)
	if len(f.voiceDeletes) != 2 {
		t.Fatal("did not retry deletion")
	}
}

func TestDisablingVoiceRoomsStillCleansUpExistingRooms(t *testing.T) {
	s, f, _, _ := voiceService(t)
	createVoice(t, s, map[string]string{"name": "Room"})
	handle(t, s, adminVoiceCommand("disable", nil))
	assertVoiceReply(t, f, "Voice rooms are disabled. Existing rooms will still be cleaned up.")
	for range 2 {
		if err := s.Reconcile(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if len(f.voiceDeletes) != 1 {
		t.Fatal("reconcile did not sweep disabled rooms")
	}
}

func TestOnlyAdminsCanSetTheVoiceCategory(t *testing.T) {
	s, f, _, _ := voiceService(t)
	in := adminVoiceCommand("category", map[string]string{"channel": "new-category"})
	in.User.ID = "alice"
	handle(t, s, in)
	assertVoiceReply(t, f, "Only configured admins can use this command.")
	if id, err := s.Store.VoiceCategory(context.Background(), testGuild); err != nil || id != "category" {
		t.Fatalf("category = %s, %v", id, err)
	}
	in.User.ID = "boss"
	handle(t, s, in)
	assertVoiceReply(t, f, "New voice rooms will be created in <#new-category>.")
	if id, err := s.Store.VoiceCategory(context.Background(), testGuild); err != nil || id != "new-category" {
		t.Fatalf("category = %s, %v", id, err)
	}
}

// Embedding keeps failure injection limited to the insert boundary.
type failingVoiceStore struct {
	Store
	err error
}

func (s failingVoiceStore) CreateVoiceRoom(context.Context, domain.VoiceRoom, time.Time) error {
	return s.err
}

func TestAFailedRoomInsertUsesAFreshCleanupContext(t *testing.T) {
	s, f, store, _ := voiceService(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	f.createVoiceHook = cancel
	s.Store = failingVoiceStore{Store: store, err: context.Canceled}
	_ = s.HandleDiscordInteraction(ctx, command("alice", "room", "create", map[string]string{"name": "Room"}))
	if len(f.voiceDeletes) != 1 || f.deleteContextErr != nil {
		t.Fatal("cleanup inherited cancellation")
	}
}

func TestAFailedVisibilityChangeKeepsTheCreatedRoom(t *testing.T) {
	s, f, _, v := voiceService(t)
	v.channels["alice"] = "lobby"
	f.accessErr = errors.New("denied")
	createVoice(t, s, map[string]string{"name": "Room", "visibility": "hidden"})
	assertVoiceReply(t, f, "Created <#voice-1>, but couldn't make it hidden. Try /room visibility.")
	storedVoice(t, s)
	if len(f.voiceMoves) != 0 {
		t.Fatal("moved after failed visibility")
	}
}

func TestAFailedMoveStillReportsTheCreatedRoom(t *testing.T) {
	s, f, _, v := voiceService(t)
	v.channels["alice"] = "lobby"
	f.moveErr = errors.New("denied")
	createVoice(t, s, map[string]string{"name": "Room"})
	assertVoiceReply(t, f, "Created <#voice-1>. Empty rooms are cleaned up after a few minutes.")
	storedVoice(t, s)
}

func TestInvitingTheBotIsRejected(t *testing.T) {
	s, f, _, _ := voiceService(t)
	createVoice(t, s, map[string]string{"name": "Room"})
	handle(t, s, command("alice", "room", "invite", map[string]string{"user": "bot"}))
	if len(f.voiceInvites) != 0 {
		t.Fatal("invited bot")
	}
}

func TestOwnersCanChangeTheirRoomsVisibility(t *testing.T) {
	s, f, _, _ := voiceService(t)
	createVoice(t, s, map[string]string{"name": "Room"})
	handle(t, s, command("alice", "room", "visibility", map[string]string{"mode": "locked"}))
	assertVoiceReply(t, f, "<#voice-1> is now locked.")
	if len(f.voiceAccess) != 1 || f.voiceAccess[0].mode != ports.VoiceLocked {
		t.Fatal("visibility not changed")
	}
}

func TestRoomCreateRejectsUnknownVisibility(t *testing.T) {
	s, f, _, _ := voiceService(t)
	createVoice(t, s, map[string]string{"name": "Room", "visibility": "private"})
	assertVoiceReply(t, f, "Choose open, locked, or hidden.")
	if len(f.voiceSpecs) != 0 {
		t.Fatal("created invalid room")
	}
}
