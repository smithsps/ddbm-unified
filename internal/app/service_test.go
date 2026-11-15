package app

import (
	"context"
	"errors"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/smithsps/ddbm-unified/internal/discord"
	"github.com/smithsps/ddbm-unified/internal/domain"
	"github.com/smithsps/ddbm-unified/internal/ports"
	"github.com/smithsps/ddbm-unified/internal/store/sqlite"
)

const (
	testGuild   = "guild-1"
	testChannel = "channel-1"
)

// fakeDiscord records what the service publishes. It is concurrency-safe
// because board refreshes are dispatched on their own goroutine.
type fakeDiscord struct {
	voiceSpecs  []ports.VoiceRoomSpec
	voiceAccess []struct {
		guild, channel string
		mode           ports.VoiceAccess
	}
	voiceInvites                                                    [][2]string
	voiceMoves                                                      [][3]string
	voiceDeletes                                                    []string
	createVoiceErr, accessErr, inviteErr, moveErr, deleteChannelErr error
	createVoiceHook                                                 func()
	deleteContextErr                                                error

	mu         sync.Mutex
	replies    []string
	board      ports.Message
	boardRef   ports.MessageRef
	created    int
	failCreate int
	deleted    []ports.MessageRef
	failEdit   int
	members    map[string]bool

	// messages keeps every message the service posts, keyed by ID, so tests
	// that involve more than one board (a market and a role menu) can tell
	// them apart. roles is the guild's member->role state.
	messages          map[string]ports.Message
	notices           []string
	lastResponse      ports.Message
	roles             map[string]map[string]bool
	guildRoles        []ports.Role
	roleErr           error
	applicationEmojis []ports.Emoji
	createEmojiCalls  int
	createEmojiErr    error
}

func (f *fakeDiscord) RegisterGuildCommands(context.Context, string, []ports.Command) error {
	return nil
}
func (f *fakeDiscord) Acknowledge(context.Context, ports.Interaction, ports.Response) error {
	return nil
}
func (f *fakeDiscord) EditOriginalResponse(_ context.Context, _ ports.Interaction, m ports.Message) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.replies = append(f.replies, m.Content)
	f.lastResponse = m
	return nil
}
func (f *fakeDiscord) CreateMessage(_ context.Context, channelID string, m ports.Message) (ports.MessageRef, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failCreate > 0 {
		f.failCreate--
		return ports.MessageRef{}, errors.New("create failed")
	}
	f.created++
	ref := ports.MessageRef{ChannelID: channelID, MessageID: "message-" + strconv.Itoa(f.created)}
	if f.messages == nil {
		f.messages = map[string]ports.Message{}
	}
	f.messages[ref.MessageID] = m
	// A plain notice (an alert ping, or a "settle this by hand" message) has no
	// embeds and must not displace the board tests read back.
	if m.V2 != nil {
		f.board, f.boardRef = m, ref
	} else {
		f.notices = append(f.notices, m.Content)
	}
	return ref, nil
}
func (f *fakeDiscord) EditMessage(_ context.Context, ref ports.MessageRef, m ports.Message) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failEdit > 0 {
		f.failEdit--
		return errors.New("discord is having a moment")
	}
	if f.messages == nil {
		f.messages = map[string]ports.Message{}
	}
	f.messages[ref.MessageID] = m
	if m.V2 != nil {
		f.board = m
	}
	return nil
}
func (f *fakeDiscord) GetMessage(context.Context, ports.MessageRef) (ports.Message, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.board, nil
}
func (f *fakeDiscord) DeleteMessage(_ context.Context, ref ports.MessageRef) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deleted = append(f.deleted, ref)
	delete(f.messages, ref.MessageID)
	return nil
}
func (f *fakeDiscord) GetGuildMember(_ context.Context, guildID, userID string) (ports.GuildMember, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.members[userID] {
		return ports.GuildMember{GuildID: guildID, User: ports.User{ID: userID}, Roles: f.rolesFor(userID)}, nil
	}
	return ports.GuildMember{}, ports.ErrNotFound
}

// rolesFor must be called with the mutex held.
func (f *fakeDiscord) rolesFor(userID string) []string {
	out := []string{}
	for roleID, held := range f.roles[userID] {
		if held {
			out = append(out, roleID)
		}
	}
	sort.Strings(out)
	return out
}

func (f *fakeDiscord) ListGuildRoles(context.Context, string) ([]ports.Role, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.guildRoles, nil
}

func (f *fakeDiscord) AddGuildMemberRole(_ context.Context, _, userID, roleID string) error {
	return f.setRole(userID, roleID, true)
}

func (f *fakeDiscord) RemoveGuildMemberRole(_ context.Context, _, userID, roleID string) error {
	return f.setRole(userID, roleID, false)
}

func (f *fakeDiscord) ListApplicationEmojis(context.Context) ([]ports.Emoji, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]ports.Emoji(nil), f.applicationEmojis...), nil
}
func (f *fakeDiscord) CreateApplicationEmoji(_ context.Context, name string, _ []byte) (ports.Emoji, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.createEmojiCalls++
	if f.createEmojiErr != nil {
		return ports.Emoji{}, f.createEmojiErr
	}
	emoji := ports.Emoji{ID: "emoji-" + strconv.Itoa(f.createEmojiCalls), Name: name}
	f.applicationEmojis = append(f.applicationEmojis, emoji)
	return emoji, nil
}

func (f *fakeDiscord) setRole(userID, roleID string, held bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.roleErr != nil {
		return f.roleErr
	}
	if f.roles == nil {
		f.roles = map[string]map[string]bool{}
	}
	if f.roles[userID] == nil {
		f.roles[userID] = map[string]bool{}
	}
	f.roles[userID][roleID] = held
	return nil
}

func (f *fakeDiscord) hasRole(userID, roleID string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.roles[userID][roleID]
}
func (f *fakeDiscord) ListRecentMessages(context.Context, string, int) ([]ports.MessageWithRef, error) {
	return nil, nil
}

func (f *fakeDiscord) lastReply(t *testing.T) string {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.replies) == 0 {
		t.Fatal("the service did not answer the interaction")
	}
	return f.replies[len(f.replies)-1]
}

func (f *fakeDiscord) lastMessage(t *testing.T) ports.Message {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.replies) == 0 {
		t.Fatal("the service did not answer the interaction")
	}
	return f.lastResponse
}

func (f *fakeDiscord) currentBoard() ports.Message {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.board
}

type fixedClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fixedClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}
func (c *fixedClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

func newService(t *testing.T, admins ...string) (*Service, *fakeDiscord, *sqlite.Store, *fixedClock) {
	t.Helper()
	store, err := sqlite.Open(context.Background(), filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { store.Close() })
	fake := &fakeDiscord{members: map[string]bool{}}
	clock := &fixedClock{t: time.Date(2026, 9, 2, 12, 0, 0, 0, time.UTC)}
	adminSet := map[string]struct{}{}
	for _, id := range admins {
		adminSet[id] = struct{}{}
	}
	svc := &Service{
		Store: store, Discord: fake, Clock: clock, GuildID: testGuild,
		MarketChannelID: testChannel, Admins: adminSet,
	}
	t.Cleanup(svc.projectionWork.Wait)
	return svc, fake, store, clock
}

var interactionSeq int

func command(user, name, sub string, options map[string]string) ports.Interaction {
	interactionSeq++
	if options == nil {
		options = map[string]string{}
	}
	return ports.Interaction{
		ID: "interaction-" + strconv.Itoa(interactionSeq), GuildID: testGuild, ChannelID: testChannel,
		Kind: ports.InteractionCommand, User: ports.User{ID: user, Username: user},
		Command: name, Subcommand: sub, Options: options, Values: map[string]string{},
	}
}

func modal(user, customID string, values map[string]string) ports.Interaction {
	interactionSeq++
	return ports.Interaction{
		ID: "interaction-" + strconv.Itoa(interactionSeq), GuildID: testGuild, ChannelID: testChannel,
		Kind: ports.InteractionModal, User: ports.User{ID: user, Username: user},
		CustomID: customID, Options: map[string]string{}, Values: values,
	}
}

func handle(t *testing.T, svc *Service, in ports.Interaction) {
	t.Helper()
	if err := svc.HandleDiscordInteraction(context.Background(), in); err != nil {
		t.Fatalf("handle %s: %v", in.Command+in.CustomID, err)
	}
}

func TestGiveReportsRemainingAllowanceAndStopsAtTheLimit(t *testing.T) {
	svc, fake, _, _ := newService(t)
	handle(t, svc, command("giver", "give", "", map[string]string{"user": "taker", "token": "leader"}))
	if reply := fake.lastReply(t); !strings.Contains(reply, "leader") || !strings.Contains(reply, "0 of 1 today") {
		t.Fatalf("give reply = %q", reply)
	}
	handle(t, svc, command("giver", "give", "", map[string]string{"user": "taker", "token": "leader"}))
	if reply := fake.lastReply(t); !strings.Contains(reply, "used up") {
		t.Fatalf("second give reply = %q", reply)
	}
	handle(t, svc, command("giver", "give", "", map[string]string{"user": "giver", "token": "carry"}))
	if reply := fake.lastReply(t); !strings.Contains(reply, "yourself") {
		t.Fatalf("self-give reply = %q", reply)
	}
	// Only the one successful give above should have announced anything.
	if len(fake.notices) != 1 {
		t.Fatalf("notices = %q, want exactly one", fake.notices)
	}
}

func TestGiveAnnouncesPubliclyWithBothGiverAndRecipientTotals(t *testing.T) {
	svc, fake, _, _ := newService(t)
	handle(t, svc, command("giver", "give", "", map[string]string{"user": "taker", "token": "carry"}))
	handle(t, svc, command("someone-else", "give", "", map[string]string{"user": "taker", "token": "carry"}))
	handle(t, svc, command("giver", "give", "", map[string]string{"user": "taker", "token": "carry"}))
	if len(fake.notices) != 3 {
		t.Fatalf("notices = %q, want three", fake.notices)
	}
	// taker's third carry token overall, and giver's second one to taker.
	want := "<@giver> gave <@taker> a **carry** token! (3rd overall, <@giver>'s 2nd given to them)"
	if got := fake.notices[2]; got != want {
		t.Fatalf("notice = %q, want %q", got, want)
	}
}

func TestOnlyTheRestrictedGiverCanGiveAVoyeurcusToken(t *testing.T) {
	svc, fake, _, _ := newService(t)
	handle(t, svc, command("giver", "give", "", map[string]string{"user": "taker", "token": "voyeurcus"}))
	if reply := fake.lastReply(t); !strings.Contains(reply, "Only <@"+domain.VoyeurcusGiverID+">") {
		t.Fatalf("unrestricted giver reply = %q", reply)
	}
	if len(fake.notices) != 0 {
		t.Fatalf("notices = %q, want none: an unauthorized give must not announce", fake.notices)
	}
	handle(t, svc, command(domain.VoyeurcusGiverID, "give", "", map[string]string{"user": "taker", "token": "voyeurcus"}))
	if reply := fake.lastReply(t); !strings.Contains(reply, "voyeurcus") {
		t.Fatalf("restricted giver reply = %q", reply)
	}
	if len(fake.notices) != 1 {
		t.Fatalf("notices = %q, want one", fake.notices)
	}
}

func TestDailyPaysOncePerWindowAndOpensTheAccount(t *testing.T) {
	svc, fake, store, clock := newService(t)
	handle(t, svc, command("alice", "daily", "", nil))
	want := domain.Grant500Amount + domain.Daily50Amount
	if got, _ := store.Balance(context.Background(), testGuild, "alice"); got != want {
		t.Fatalf("balance = %d, want %d (welcome grant plus daily)", got, want)
	}
	handle(t, svc, command("alice", "daily", "", nil))
	if reply := fake.lastReply(t); !strings.Contains(reply, "Already claimed") {
		t.Fatalf("second daily reply = %q", reply)
	}
	clock.advance(24 * time.Hour)
	handle(t, svc, command("alice", "daily", "", nil))
	if got, _ := store.Balance(context.Background(), testGuild, "alice"); got != want+domain.Daily50Amount {
		t.Fatalf("balance after the next window = %d", got)
	}
}

// createMarket drives the real prop-creation path and returns the market ID
// together with the identity encoded in its board buttons.
func createMarket(t *testing.T, svc *Service, fake *fakeDiscord, creator string, lockMinutes int) (string, discord.MarketIdentity) {
	t.Helper()
	in := modal(creator, "ddbm.bet|prop", map[string]string{
		"title": "Does it happen?", "option_yes": "Yes", "option_no": "No",
		"locks_in": strconv.Itoa(lockMinutes),
	})
	handle(t, svc, in)
	board := fake.currentBoard()
	if len(board.Components) != 2 {
		t.Fatalf("new board has %d buttons, want 2", len(board.Components))
	}
	action, ok := discord.ParseMarketCustomID(board.Components[0].CustomID)
	if !ok {
		t.Fatalf("board button custom ID is unparseable: %q", board.Components[0].CustomID)
	}
	if action.Identity.MarketID != in.ID {
		t.Fatalf("board is for market %q, want %q", action.Identity.MarketID, in.ID)
	}
	return in.ID, action.Identity
}

func TestPropCreatesOneBoardAndBetsUpdateIt(t *testing.T) {
	svc, fake, store, _ := newService(t)
	marketID, identity := createMarket(t, svc, fake, "creator", 60)
	if fake.created != 1 {
		t.Fatalf("posted %d boards for one market, want 1", fake.created)
	}
	handle(t, svc, modal("alice", identity.CustomID("place", domain.SideWin), map[string]string{"amount": "150"}))
	if reply := fake.lastReply(t); !strings.Contains(reply, "Yes") {
		t.Fatalf("bet reply = %q", reply)
	}
	if err := svc.ProjectMarket(context.Background(), marketID); err != nil {
		t.Fatalf("project: %v", err)
	}
	board := fake.currentBoard()
	if board.V2 == nil || !strings.Contains(board.V2.Lines[0], "150 coins") {
		t.Fatalf("board does not show the stake: %+v", board.V2)
	}
	if !strings.Contains(strings.Join(board.V2.Lines, "\n"), "**Bets**\nWin: alice (150)") {
		t.Fatalf("board does not show the bettor: %+v", board.V2)
	}
	if fake.created != 1 {
		t.Fatalf("a bet posted a second board (%d total)", fake.created)
	}
	if got, _ := store.Balance(context.Background(), testGuild, "alice"); got != domain.Grant500Amount-150 {
		t.Fatalf("bettor balance = %d, want %d", got, domain.Grant500Amount-150)
	}
}

func TestStaleBoardButtonIsRefused(t *testing.T) {
	svc, fake, _, _ := newService(t)
	_, identity := createMarket(t, svc, fake, "creator", 60)
	stale := discord.MarketIdentity{MarketID: identity.MarketID, Nonce: "not-the-current-nonce"}
	handle(t, svc, modal("alice", stale.CustomID("place", domain.SideWin), map[string]string{"amount": "10"}))
	if reply := fake.lastReply(t); !strings.Contains(reply, "replaced") {
		t.Fatalf("stale button reply = %q", reply)
	}
}

func TestResolverWithoutAStakeSettlesImmediately(t *testing.T) {
	svc, fake, store, _ := newService(t)
	marketID, identity := createMarket(t, svc, fake, "creator", 60)
	handle(t, svc, modal("alice", identity.CustomID("place", domain.SideWin), map[string]string{"amount": "100"}))
	handle(t, svc, modal("bob", identity.CustomID("place", domain.SideLose), map[string]string{"amount": "100"}))
	handle(t, svc, command("creator", "bet", "resolve", map[string]string{"market": marketID, "outcome": domain.SideWin}))
	if reply := fake.lastReply(t); !strings.Contains(reply, "settled") {
		t.Fatalf("resolve reply = %q", reply)
	}
	m, err := store.GetMarket(context.Background(), testGuild, marketID)
	if err != nil || m.State != domain.MarketResolved {
		t.Fatalf("market state = %s (err=%v), want resolved", m.State, err)
	}
	if got, _ := store.Balance(context.Background(), testGuild, "alice"); got != domain.Grant500Amount+100 {
		t.Fatalf("winner balance = %d, want %d", got, domain.Grant500Amount+100)
	}
}

func TestResolverWithAStakeWaitsForSomeoneElse(t *testing.T) {
	svc, fake, store, _ := newService(t)
	marketID, identity := createMarket(t, svc, fake, "creator", 60)
	handle(t, svc, modal("creator", identity.CustomID("place", domain.SideWin), map[string]string{"amount": "100"}))
	handle(t, svc, modal("bob", identity.CustomID("place", domain.SideLose), map[string]string{"amount": "100"}))
	handle(t, svc, command("creator", "bet", "resolve", map[string]string{"market": marketID, "outcome": domain.SideWin}))
	if reply := fake.lastReply(t); !strings.Contains(reply, "someone else must confirm") {
		t.Fatalf("resolve reply = %q", reply)
	}
	m, _ := store.GetMarket(context.Background(), testGuild, marketID)
	if m.State != domain.MarketPendingConfirmation {
		t.Fatalf("market state = %s, want pending_confirmation", m.State)
	}
	// The resolver cannot wave their own call through, even from the board.
	handle(t, svc, command("creator", "bet", "confirm", map[string]string{"market": marketID}))
	if reply := fake.lastReply(t); !strings.Contains(reply, "other than whoever called") {
		t.Fatalf("self-confirm reply = %q", reply)
	}
	handle(t, svc, command("bob", "bet", "confirm", map[string]string{"market": marketID}))
	if reply := fake.lastReply(t); !strings.Contains(reply, "Confirmed") {
		t.Fatalf("confirm reply = %q", reply)
	}
	if m, _ = store.GetMarket(context.Background(), testGuild, marketID); m.State != domain.MarketResolved {
		t.Fatalf("market state after confirmation = %s", m.State)
	}
}

func TestOnlyCreatorOrAdminCanManageAMarket(t *testing.T) {
	svc, fake, _, _ := newService(t, "boss")
	marketID, _ := createMarket(t, svc, fake, "creator", 60)
	handle(t, svc, command("stranger", "bet", "lock", map[string]string{"market": marketID}))
	if reply := fake.lastReply(t); !strings.Contains(reply, "creator or an admin") {
		t.Fatalf("stranger lock reply = %q", reply)
	}
	handle(t, svc, command("boss", "bet", "lock", map[string]string{"market": marketID}))
	if reply := fake.lastReply(t); !strings.Contains(reply, "Locked") {
		t.Fatalf("admin lock reply = %q", reply)
	}
}

func TestReconcileLocksDueMarketsAndRepublishesLostBoards(t *testing.T) {
	svc, fake, store, clock := newService(t)
	marketID, _ := createMarket(t, svc, fake, "creator", 30)
	clock.advance(31 * time.Minute)
	if err := svc.Reconcile(context.Background()); err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	m, _ := store.GetMarket(context.Background(), testGuild, marketID)
	if m.State != domain.MarketLocked {
		t.Fatalf("market state = %s, want locked", m.State)
	}
	if board := fake.currentBoard(); len(board.Components) != 0 {
		t.Fatalf("a locked board still offers %d betting buttons", len(board.Components))
	}
	// A board that was deleted in Discord is posted again by the next pass.
	if err := store.ResetProjection(context.Background(), marketID, clock.Now()); err != nil {
		t.Fatalf("reset projection: %v", err)
	}
	if err := svc.Reconcile(context.Background()); err != nil {
		t.Fatalf("second reconcile: %v", err)
	}
	if fake.created != 2 {
		t.Fatalf("posted %d boards, want a replacement for the deleted one", fake.created)
	}
}

func TestReconcileIsQuietWhenEveryBoardIsCurrent(t *testing.T) {
	svc, fake, _, _ := newService(t)
	createMarket(t, svc, fake, "creator", 60)
	for i := 0; i < 3; i++ {
		if err := svc.Reconcile(context.Background()); err != nil {
			t.Fatalf("reconcile: %v", err)
		}
	}
	if fake.created != 1 {
		t.Fatalf("repeated reconciliation posted %d boards, want 1", fake.created)
	}
}

// A bet does not change the market's revision, so a board refresh that fails
// right after one must still be repaired by the background pass.
func TestFailedBoardRefreshAfterABetIsRepaired(t *testing.T) {
	svc, fake, _, clock := newService(t)
	marketID, identity := createMarket(t, svc, fake, "creator", 60)
	fake.mu.Lock()
	fake.failEdit = 5
	fake.mu.Unlock()
	handle(t, svc, modal("alice", identity.CustomID("place", domain.SideWin), map[string]string{"amount": "120"}))
	if err := svc.ProjectMarket(context.Background(), marketID); err == nil {
		t.Fatal("expected the board refresh to fail while Discord is failing")
	}
	if board := fake.currentBoard(); board.V2 == nil || !strings.Contains(board.V2.Lines[0], "0 coins") {
		t.Fatalf("board unexpectedly updated: %#v", board.V2)
	}
	fake.mu.Lock()
	fake.failEdit = 0
	fake.mu.Unlock()
	// The failed board is in retry backoff, which the reconciliation pass
	// respects; it is republished once that backoff has elapsed.
	if err := svc.Reconcile(context.Background()); err != nil {
		t.Fatalf("reconcile during backoff: %v", err)
	}
	if board := fake.currentBoard(); board.V2 == nil || !strings.Contains(board.V2.Lines[0], "0 coins") {
		t.Fatal("reconciliation ignored the retry backoff")
	}
	clock.advance(31 * time.Minute)
	if err := svc.Reconcile(context.Background()); err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	if board := fake.currentBoard(); board.V2 == nil || !strings.Contains(board.V2.Lines[0], "120 coins") {
		t.Fatalf("board after repair shows %#v, want 120 coins", board.V2)
	}
}

func (f *fakeDiscord) CreateVoiceRoom(_ context.Context, spec ports.VoiceRoomSpec) (string, error) {
	f.mu.Lock()
	f.voiceSpecs = append(f.voiceSpecs, spec)
	id := "voice-" + strconv.Itoa(len(f.voiceSpecs))
	hook, err := f.createVoiceHook, f.createVoiceErr
	f.mu.Unlock()
	if hook != nil {
		hook()
	}
	return id, err
}
func (f *fakeDiscord) SetVoiceRoomAccess(_ context.Context, guild, channel string, mode ports.VoiceAccess) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.voiceAccess = append(f.voiceAccess, struct {
		guild, channel string
		mode           ports.VoiceAccess
	}{guild, channel, mode})
	return f.accessErr
}
func (f *fakeDiscord) AllowVoiceRoomMember(_ context.Context, channel, user string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.voiceInvites = append(f.voiceInvites, [2]string{channel, user})
	return f.inviteErr
}
func (f *fakeDiscord) MoveGuildMember(_ context.Context, guild, user, channel string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.voiceMoves = append(f.voiceMoves, [3]string{guild, user, channel})
	return f.moveErr
}
func (f *fakeDiscord) DeleteChannel(ctx context.Context, channel string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.voiceDeletes = append(f.voiceDeletes, channel)
	f.deleteContextErr = ctx.Err()
	return f.deleteChannelErr
}

type fakeVoiceStates struct {
	counts   map[string]int
	channels map[string]string
	known    bool
}

func (f *fakeVoiceStates) ChannelMemberCount(_, channel string) (int, bool) {
	return f.counts[channel], f.known
}
func (f *fakeVoiceStates) MemberChannel(_, user string) (string, bool) {
	return f.channels[user], f.known
}
