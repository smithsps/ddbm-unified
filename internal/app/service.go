package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/smithsps/ddbm-unified/internal/discord"
	"github.com/smithsps/ddbm-unified/internal/domain"
	"github.com/smithsps/ddbm-unified/internal/ports"
	"github.com/smithsps/ddbm-unified/internal/riot"
)

// Service implements ports.Handler. The dispatcher has already acknowledged
// the interaction before a method here runs, so every reply is an edit of that
// deferred, ephemeral response.
type Service struct {
	// Background refreshes must finish before folding removes their boards.
	projectionMu   sync.Mutex
	projectionWork sync.WaitGroup
	// Pick defaults to math/rand/v2.IntN when nil; tests set it for repeatable names.
	Pick func(n int) int
	// Nil Voice or empty BotUserID means voice room creation is inert.
	Voice           ports.VoiceStates
	BotUserID       string
	Store           Store
	Discord         ports.Discord
	Clock           ports.Clock
	GuildID         string
	MarketChannelID string
	Admins          map[string]struct{}
	Logger          *slog.Logger

	// AlertRoleID is pinged when a market opens and granted to members who opt
	// in with /bet alerts. RecordRoleIDs maps a betting record to the role that
	// marks its holder. Both are optional: empty means the feature is inert.
	AlertRoleID   string
	RecordRoleIDs map[string]string
	// RiotAPI validates a Riot ID before the admin-only /admin riot link command
	// replaces a member's tracked account. It is nil when League integration is disabled.
	RiotAPI        riot.API
	Champions      riot.ChampionData
	ChampionEmojis *ChampionEmojis
	RoleEmojis     *RoleEmojis
}

func (s *Service) now() time.Time {
	return s.Clock.Now()
}

func (s *Service) log(format string, args ...any) {
	logger := s.Logger
	if logger == nil {
		logger = slog.Default()
	}
	logger.Info(fmt.Sprintf(format, args...))
}

func (s *Service) IsAdmin(userID string) bool {
	_, ok := s.Admins[userID]
	return ok
}

// HandleDiscordInteraction routes one acknowledged interaction. It never
// returns an error to the caller for a user mistake: those are answered in
// Discord. A returned error means the interaction could not be answered.
func (s *Service) HandleDiscordInteraction(ctx context.Context, in ports.Interaction) error {
	if in.GuildID != s.GuildID {
		return s.reply(ctx, in, "This bot only works in its configured server.")
	}
	s.rememberMember(ctx, in)
	switch in.Kind {
	case ports.InteractionCommand:
		return s.handleCommand(ctx, in)
	case ports.InteractionComponent:
		return s.handleComponent(ctx, in)
	case ports.InteractionModal:
		return s.handleModal(ctx, in)
	}
	return s.reply(ctx, in, "That interaction is not supported.")
}

func (s *Service) handleCommand(ctx context.Context, in ports.Interaction) error {
	switch in.Command {
	case "room":
		return s.room(ctx, in)
	case "give":
		return s.give(ctx, in)
	case "token":
		if in.Subcommand == "leaderboard" {
			return s.tokenLeaderboard(ctx, in)
		}
		return s.tokenCheck(ctx, in)
	case "balance":
		return s.balance(ctx, in)
	case "daily":
		return s.daily(ctx, in)
	case "bet":
		return s.bet(ctx, in)
	case "admin":
		return s.adminCommand(ctx, in)
	}
	return s.reply(ctx, in, "Unknown command.")
}

func (s *Service) adminCommand(ctx context.Context, in ports.Interaction) error {
	if !s.IsAdmin(in.User.ID) {
		return s.reply(ctx, in, "Only configured admins can use this command.")
	}
	switch in.SubcommandGroup {
	case "voice":
		return s.adminVoice(ctx, in)
	case "economy":
		return s.adminEconomy(ctx, in)
	case "markets":
		return s.adminMarkets(ctx, in)
	case "riot":
		return s.adminRiot(ctx, in)
	case "roles":
		return s.adminRoles(ctx, in)
	}
	return s.reply(ctx, in, "Unknown admin command.")
}

func (s *Service) handleComponent(ctx context.Context, in ports.Interaction) error {
	if handled, err := s.adminConfirmation(ctx, in); handled {
		return err
	}
	if roleAction, ok := discord.ParseRoleMenuCustomID(in.CustomID); ok {
		return s.roleMenuComponent(ctx, in, roleAction)
	}
	action, ok := discord.ParseMarketCustomID(in.CustomID)
	if !ok {
		return s.reply(ctx, in, "That button is no longer valid.")
	}
	if err := s.checkBoardIdentity(ctx, action.Identity); err != nil {
		return s.reply(ctx, in, "%s", err.Error())
	}
	// These handlers return storage errors without replying; answering here
	// keeps the member from staring at "thinking…" forever.
	var err error
	switch action.Action {
	case "next":
		err = s.openNextGame(ctx, in, action)
	case "side":
		err = s.showSlip(ctx, in, action.Identity.MarketID, action.Value, "")
	case "quick":
		err = s.quickBet(ctx, in, action)
	case "daily":
		err = s.claimDailyFromSlip(ctx, in, action)
	case "alerts":
		return s.toggleAlerts(ctx, in)
	case "confirm":
		return s.confirmMarket(ctx, in, action.Identity.MarketID)
	default:
		return s.reply(ctx, in, "That button is no longer valid.")
	}
	if err != nil {
		return s.fail(ctx, in, "finish that", err)
	}
	return nil
}

func (s *Service) handleModal(ctx context.Context, in ports.Interaction) error {
	if in.CustomID == "ddbm.bet|prop" {
		return s.createProp(ctx, in)
	}
	action, ok := discord.ParseMarketCustomID(in.CustomID)
	if !ok || action.Action != "place" {
		return s.reply(ctx, in, "That form is no longer valid.")
	}
	if err := s.checkBoardIdentity(ctx, action.Identity); err != nil {
		return s.reply(ctx, in, "%s", err.Error())
	}
	amount, err := parseAmount(in.Values["amount"])
	if err != nil {
		return s.reply(ctx, in, "Enter a whole number of coins.")
	}
	return s.placeBet(ctx, in, action.Identity.MarketID, action.Value, amount)
}

// checkBoardIdentity rejects a button whose nonce does not match the board
// currently stored for that market, which is what makes a stale or forged
// custom ID inert.
func (s *Service) checkBoardIdentity(ctx context.Context, identity discord.MarketIdentity) error {
	projection, err := s.Store.GetMarketProjection(ctx, identity.MarketID)
	if err != nil {
		return errors.New("That market is no longer available.")
	}
	if projection.Nonce != identity.Nonce {
		return errors.New("That board has been replaced — use the current one.")
	}
	return nil
}

func (s *Service) rememberMember(ctx context.Context, in ports.Interaction) {
	name := in.User.DisplayName
	if name == "" {
		name = in.User.Username
	}
	if in.User.ID == "" || name == "" {
		return
	}
	if err := s.Store.UpsertGuildMember(ctx, domain.GuildMember{
		GuildID: s.GuildID, UserID: in.User.ID, DisplayName: name, UpdatedAt: s.now(),
	}); err != nil {
		s.log("could not cache member %s: %v", in.User.ID, err)
	}
}

// requireManager allows the market's creator or a configured admin.
func (s *Service) requireManager(ctx context.Context, in ports.Interaction, marketID string) error {
	if marketID == "" {
		return errors.New("Name the market.")
	}
	if s.IsAdmin(in.User.ID) {
		return nil
	}
	creator, err := s.Store.MarketCreator(ctx, s.GuildID, marketID)
	if errors.Is(err, domain.ErrNotFound) {
		return errors.New("No such market.")
	}
	if err != nil {
		return errors.New("Could not check who owns that market.")
	}
	if creator != in.User.ID {
		return errors.New("Only the market's creator or an admin can do that.")
	}
	return nil
}

// projectInBackground refreshes a board without making the member wait for
// Discord. The reconciliation pass repairs anything this misses.
func (s *Service) projectInBackground(marketID string) {
	s.projectionWork.Add(1)
	go func() {
		defer s.projectionWork.Done()
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := s.ProjectMarket(ctx, marketID); err != nil {
			s.log("could not refresh the board for market %s: %v", marketID, err)
		}
	}()
}

// ---------------------------------------------------------------- replies ---

func (s *Service) reply(ctx context.Context, in ports.Interaction, format string, args ...any) error {
	return s.Discord.EditOriginalResponse(ctx, in, ports.Message{Content: fmt.Sprintf(format, args...)})
}

// fail tells the member the action did not happen and keeps the detail in the
// log, where it belongs.
func (s *Service) fail(ctx context.Context, in ports.Interaction, what string, cause error) error {
	s.log("could not %s for %s: %v", what, in.User.ID, cause)
	return s.reply(ctx, in, "Something went wrong and I could not %s.", what)
}

// parseAmount accepts what Discord actually sends for an integer option, which
// arrives as a JSON number and can be formatted in scientific notation.
func parseAmount(raw string) (int64, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, errors.New("empty amount")
	}
	if n, err := strconv.ParseInt(raw, 10, 64); err == nil {
		return n, nil
	}
	f, err := strconv.ParseFloat(raw, 64)
	if err != nil || f != float64(int64(f)) {
		return 0, errors.New("not a whole number")
	}
	return int64(f), nil
}
