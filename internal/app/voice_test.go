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

func TestRoomCreateRejectsAnOverlongName(t *testing.T) {
	s, f, _, _ := voiceService(t)
	for _, name := range []string{strings.Repeat("x", 101), strings.Repeat("界", 101)} {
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
	assertVoiceReply(t, f, "Voice rooms and the hub are disabled. Existing rooms will still be cleaned up.")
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
	if id, err := s.Store.VoiceSettings(context.Background(), testGuild); err != nil || id.CategoryID != "category" {
		t.Fatalf("category = %v, %v", id, err)
	}
	in.User.ID = "boss"
	handle(t, s, in)
	assertVoiceReply(t, f, "New voice rooms will be created in <#new-category>.")
	if id, err := s.Store.VoiceSettings(context.Background(), testGuild); err != nil || id.CategoryID != "new-category" {
		t.Fatalf("category = %v, %v", id, err)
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

func hubService(t *testing.T) (*Service, *fakeDiscord, *sqlite.Store, ports.VoiceJoin) {
	t.Helper()
	s, f, store, _ := voiceService(t)
	s.Pick = func(int) int { return 2 }
	if err := store.SetVoiceHub(context.Background(), testGuild, "hub", s.now()); err != nil {
		t.Fatal(err)
	}
	return s, f, store, ports.VoiceJoin{GuildID: testGuild, UserID: "alice", DisplayName: "Ally", ChannelID: "hub"}
}

func joinHub(t *testing.T, s *Service, join ports.VoiceJoin) {
	t.Helper()
	if err := s.HandleVoiceJoin(context.Background(), join); err != nil {
		t.Fatal(err)
	}
}

func TestJoiningTheHubCreatesARoomAndMovesYouIn(t *testing.T) {
	s, f, _, join := hubService(t)
	joinHub(t, s, join)
	want := ports.VoiceRoomSpec{GuildID: testGuild, ParentID: "category", Name: domain.RoomNames[2], OwnerID: "alice", BotUserID: "bot"}
	if len(f.voiceSpecs) != 1 || f.voiceSpecs[0] != want || len(f.voiceAccess) != 0 {
		t.Fatalf("specs = %+v, access = %+v", f.voiceSpecs, f.voiceAccess)
	}
	if len(f.voiceMoves) != 1 || f.voiceMoves[0] != [3]string{testGuild, "alice", storedVoice(t, s).ChannelID} {
		t.Fatalf("moves = %v", f.voiceMoves)
	}
}

func TestJoiningTheHubWithARoomMovesYouBackToIt(t *testing.T) {
	s, f, _, join := hubService(t)
	joinHub(t, s, join)
	joinHub(t, s, join)
	if len(f.voiceSpecs) != 1 || len(f.voiceMoves) != 2 || f.voiceMoves[0] != f.voiceMoves[1] {
		t.Fatalf("specs = %v, moves = %v", f.voiceSpecs, f.voiceMoves)
	}
}

func TestJoiningAnotherChannelDoesNothing(t *testing.T) {
	s, f, _, join := hubService(t)
	join.ChannelID = "other"
	joinHub(t, s, join)
	if len(f.voiceSpecs) != 0 || len(f.voiceMoves) != 0 {
		t.Fatal("acted outside hub")
	}
}

func TestTheHubIsInertWithoutSettings(t *testing.T) {
	s, f, store, join := hubService(t)
	if err := store.ClearVoiceCategory(context.Background(), testGuild); err != nil {
		t.Fatal(err)
	}
	joinHub(t, s, join)
	if len(f.voiceSpecs) != 0 || len(f.voiceMoves) != 0 {
		t.Fatal("acted without settings")
	}
}

func TestAFailedHubCreateLeavesNoRoomBehind(t *testing.T) {
	s, f, store, join := hubService(t)
	failure := errors.New("insert failed")
	s.Store = failingVoiceStore{Store: store, err: failure}
	if err := s.HandleVoiceJoin(context.Background(), join); !errors.Is(err, failure) {
		t.Fatalf("join: %v", err)
	}
	if len(f.voiceDeletes) != 1 || len(f.voiceMoves) != 0 {
		t.Fatal("failed cleanup or moved member")
	}
	if _, err := store.VoiceRoomByOwner(context.Background(), testGuild, "alice"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("room: %v", err)
	}
	s.Store = store
	joinHub(t, s, join)
	if len(f.voiceMoves) != 1 {
		t.Fatal("retry failed")
	}
}

func TestSettingTheHubBeforeACategoryIsRejected(t *testing.T) {
	s, f, store, _ := voiceService(t)
	if err := store.ClearVoiceCategory(context.Background(), testGuild); err != nil {
		t.Fatal(err)
	}
	handle(t, s, adminVoiceCommand("hub", map[string]string{"channel": "hub"}))
	assertVoiceReply(t, f, "Set a category with /admin voice category first.")
}

func TestRoomCreateWithoutANameGetsAGeneratedName(t *testing.T) {
	for _, name := range []string{"", "  "} {
		s, f, _, _ := hubService(t)
		createVoice(t, s, map[string]string{"name": name})
		if len(f.voiceSpecs) != 1 || f.voiceSpecs[0].Name != domain.RoomNames[2] {
			t.Fatalf("specs = %v", f.voiceSpecs)
		}
	}
}

func TestWithChampionNamesOffTheHubNamesTheRoomAfterItsOwner(t *testing.T) {
	s, f, store, join := hubService(t)
	if err := store.SetVoiceChampionNames(context.Background(), testGuild, false, s.now()); err != nil {
		t.Fatal(err)
	}
	joinHub(t, s, join)
	if f.voiceSpecs[0].Name != "Ally's room" {
		t.Fatal(f.voiceSpecs[0].Name)
	}
}

func TestWithChampionNamesOffRoomCreateNamesTheRoomAfterItsOwner(t *testing.T) {
	for _, display := range []string{"Ally", ""} {
		s, f, store, _ := hubService(t)
		if err := store.SetVoiceChampionNames(context.Background(), testGuild, false, s.now()); err != nil {
			t.Fatal(err)
		}
		in := command("alice", "room", "create", nil)
		in.User.DisplayName = display
		in.User.Username = "Alice"
		handle(t, s, in)
		want := "Ally's room"
		if display == "" {
			want = "Alice's room"
		}
		if f.voiceSpecs[0].Name != want {
			t.Fatal(f.voiceSpecs[0].Name)
		}
	}
}

func TestAnExplicitNameIsKeptWhateverTheNamesSetting(t *testing.T) {
	for _, enabled := range []bool{true, false} {
		s, f, store, _ := hubService(t)
		if err := store.SetVoiceChampionNames(context.Background(), testGuild, enabled, s.now()); err != nil {
			t.Fatal(err)
		}
		createVoice(t, s, map[string]string{"name": "My room"})
		if f.voiceSpecs[0].Name != "My room" {
			t.Fatal(f.voiceSpecs[0].Name)
		}
	}
}

func TestTheHubIsInertWithoutTheGatewayOrBotIdentity(t *testing.T) {
	for _, missing := range []string{"gateway", "bot", "hub"} {
		t.Run(missing, func(t *testing.T) {
			s, f, store, join := hubService(t)
			switch missing {
			case "gateway":
				s.Voice = nil
			case "bot":
				s.BotUserID = ""
			case "hub":
				if err := store.SetVoiceHub(context.Background(), testGuild, "", s.now()); err != nil {
					t.Fatal(err)
				}
			}
			joinHub(t, s, join)
			if len(f.voiceSpecs) != 0 || len(f.voiceMoves) != 0 {
				t.Fatal("inactive hub acted")
			}
		})
	}
}

func TestAFailedHubMoveReusesTheRoomOnRetry(t *testing.T) {
	s, f, _, join := hubService(t)
	failure := errors.New("move denied")
	f.moveErr = failure
	if err := s.HandleVoiceJoin(context.Background(), join); !errors.Is(err, failure) {
		t.Fatalf("join: %v", err)
	}
	storedVoice(t, s)
	f.moveErr = nil
	joinHub(t, s, join)
	if len(f.voiceSpecs) != 1 || len(f.voiceMoves) != 2 {
		t.Fatalf("specs = %v, moves = %v", f.voiceSpecs, f.voiceMoves)
	}
}

func TestAFailedHubChannelCreateCanBeRetried(t *testing.T) {
	s, f, store, join := hubService(t)
	failure := errors.New("create denied")
	f.createVoiceErr = failure
	if err := s.HandleVoiceJoin(context.Background(), join); !errors.Is(err, failure) {
		t.Fatalf("join: %v", err)
	}
	if _, err := store.VoiceRoomByOwner(context.Background(), testGuild, "alice"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("room: %v", err)
	}
	if len(f.voiceMoves) != 0 {
		t.Fatal("moved after failed create")
	}
	f.createVoiceErr = nil
	joinHub(t, s, join)
	storedVoice(t, s)
}

func TestVoiceHubAndNamesSettingsReplyWithTheirNewBehavior(t *testing.T) {
	s, f, store, _ := voiceService(t)
	handle(t, s, adminVoiceCommand("hub", map[string]string{"channel": "hub"}))
	assertVoiceReply(t, f, "Joining <#hub> now creates a room.")
	for _, enabled := range []string{"false", "true"} {
		handle(t, s, adminVoiceCommand("names", map[string]string{"enabled": enabled}))
		want := "Generated rooms will be named after their owner."
		if enabled == "true" {
			want = "Generated rooms will get champion names."
		}
		assertVoiceReply(t, f, want)
		got, err := store.VoiceSettings(context.Background(), testGuild)
		if err != nil || got.HubChannelID != "hub" || got.ChampionNames != (enabled == "true") {
			t.Fatalf("settings = %+v, %v", got, err)
		}
	}
}

func TestSettingChampionNamesBeforeACategoryIsRejected(t *testing.T) {
	s, f, store, _ := voiceService(t)
	if err := store.ClearVoiceCategory(context.Background(), testGuild); err != nil {
		t.Fatal(err)
	}
	handle(t, s, adminVoiceCommand("names", map[string]string{"enabled": "false"}))
	assertVoiceReply(t, f, "Set a category with /admin voice category first.")
}
