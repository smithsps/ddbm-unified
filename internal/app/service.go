package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/smithsps/ddbm-unified/internal/discord"
	"github.com/smithsps/ddbm-unified/internal/domain"
	"github.com/smithsps/ddbm-unified/internal/ports"
	"github.com/smithsps/ddbm-unified/internal/store/sqlite"
)

// Service implements ports.Handler. The dispatcher has already acknowledged
// the interaction before a method here runs, so every reply is an edit of that
// deferred, ephemeral response.
type Service struct {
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
}

func (s *Service) now() time.Time {
	if s.Clock != nil {
		return s.Clock.Now()
	}
	return time.Now()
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
	}
	return s.reply(ctx, in, "Unknown command.")
}

func (s *Service) handleComponent(ctx context.Context, in ports.Interaction) error {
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
	if action.Action == "confirm" {
		return s.confirmMarket(ctx, in, action.Identity.MarketID)
	}
	return s.reply(ctx, in, "That button is no longer valid.")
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
	if err := s.Store.UpsertGuildMember(ctx, sqlite.GuildMember{
		GuildID: s.GuildID, UserID: in.User.ID, DisplayName: name, UpdatedAt: s.now(),
	}); err != nil {
		s.log("could not cache member %s: %v", in.User.ID, err)
	}
}

// ---------------------------------------------------------------- vanity ---

func (s *Service) give(ctx context.Context, in ports.Interaction) error {
	recipient := in.Options["user"]
	kind := domain.VanityType(in.Options["token"])
	if recipient == "" {
		return s.reply(ctx, in, "Pick someone to give a token to.")
	}
	if _, err := kind.Limit(); err != nil {
		return s.reply(ctx, in, "That is not a token type.")
	}
	if recipient == in.User.ID {
		return s.reply(ctx, in, "You cannot give yourself a token.")
	}
	err := s.Store.ClaimVanity(ctx, domain.VanityClaimRequest{
		GuildID: s.GuildID, GiverID: in.User.ID, RecipientID: recipient,
		Type: kind, RequestKey: "give:" + in.ID, Now: s.now(),
	})
	if errors.Is(err, sqlite.ErrConflict) {
		return s.reply(ctx, in, "You have used up your **%s** tokens for now.", kind)
	}
	if err != nil {
		return s.fail(ctx, in, "give a token", err)
	}
	daily, weekly, err := s.Store.VanityTotals(ctx, s.GuildID, in.User.ID, kind, s.now())
	if err != nil {
		return s.reply(ctx, in, "Gave <@%s> a **%s** token.", recipient, kind)
	}
	limit, _ := kind.Limit()
	remaining := fmt.Sprintf("%d of %d today", limit.Daily-daily, limit.Daily)
	if limit.Weekly > 0 {
		remaining += fmt.Sprintf(", %d of %d this week", limit.Weekly-weekly, limit.Weekly)
	}
	return s.reply(ctx, in, "Gave <@%s> a **%s** token. You have %s left.", recipient, kind, remaining)
}

func (s *Service) tokenCheck(ctx context.Context, in ports.Interaction) error {
	received, err := s.Store.VanityReceived(ctx, s.GuildID, in.User.ID)
	if err != nil {
		return s.fail(ctx, in, "read your tokens", err)
	}
	now := s.now()
	lines := []string{"**Your tokens**"}
	for _, kind := range vanityTypes() {
		limit, _ := kind.Limit()
		daily, weekly, err := s.Store.VanityTotals(ctx, s.GuildID, in.User.ID, kind, now)
		if err != nil {
			return s.fail(ctx, in, "read your token limits", err)
		}
		line := fmt.Sprintf("%s — received **%d**, %d/%d left today", kind, received[kind], limit.Daily-daily, limit.Daily)
		if limit.Weekly > 0 {
			line += fmt.Sprintf(", %d/%d left this week", limit.Weekly-weekly, limit.Weekly)
		}
		lines = append(lines, line)
	}
	return s.reply(ctx, in, "%s", strings.Join(lines, "\n"))
}

func (s *Service) tokenLeaderboard(ctx context.Context, in ports.Interaction) error {
	kinds := vanityTypes()
	perKind := 3
	if chosen := domain.VanityType(in.Options["token"]); chosen != "" {
		if _, err := chosen.Limit(); err != nil {
			return s.reply(ctx, in, "That is not a token type.")
		}
		kinds, perKind = []domain.VanityType{chosen}, 10
	}
	lines := []string{}
	for _, kind := range kinds {
		leaders, err := s.Store.VanityTopRecipients(ctx, s.GuildID, kind, perKind)
		if err != nil {
			return s.fail(ctx, in, "read the leaderboard", err)
		}
		lines = append(lines, fmt.Sprintf("**%s**", kind))
		if len(leaders) == 0 {
			lines = append(lines, "_nobody yet_")
			continue
		}
		for i, leader := range leaders {
			lines = append(lines, fmt.Sprintf("%d. <@%s> — %d", i+1, leader.UserID, leader.Claims))
		}
	}
	return s.reply(ctx, in, "%s", strings.Join(lines, "\n"))
}

func vanityTypes() []domain.VanityType {
	return []domain.VanityType{domain.VanityCarry, domain.VanityLeader, domain.VanityStreamer, domain.VanityToxic}
}

// --------------------------------------------------------------- economy ---

// ensureWelcome grants the starting balance the first time a member touches
// the economy. Its request key is stable, so it can only ever pay out once.
func (s *Service) ensureWelcome(ctx context.Context, userID string) error {
	_, _, err := s.Store.ClaimGrant(ctx, domain.GrantRequest{
		GuildID: s.GuildID, UserID: userID, Kind: domain.GrantWelcome,
		RequestKey: "welcome:" + s.GuildID + ":" + userID, Now: s.now(),
	})
	return err
}

func (s *Service) balance(ctx context.Context, in ports.Interaction) error {
	if err := s.ensureWelcome(ctx, in.User.ID); err != nil {
		return s.fail(ctx, in, "open your account", err)
	}
	coins, err := s.Store.Balance(ctx, s.GuildID, in.User.ID)
	if err != nil {
		return s.fail(ctx, in, "read your balance", err)
	}
	return s.reply(ctx, in, "You have **%d** coins.", coins)
}

func (s *Service) daily(ctx context.Context, in ports.Interaction) error {
	if err := s.ensureWelcome(ctx, in.User.ID); err != nil {
		return s.fail(ctx, in, "open your account", err)
	}
	now := s.now()
	_, claimed, err := s.Store.ClaimGrant(ctx, domain.GrantRequest{
		GuildID: s.GuildID, UserID: in.User.ID, Kind: domain.GrantDaily,
		RequestKey: "daily:" + in.ID, Now: now,
	})
	if err != nil {
		return s.fail(ctx, in, "claim your daily coins", err)
	}
	coins, err := s.Store.Balance(ctx, s.GuildID, in.User.ID)
	if err != nil {
		return s.fail(ctx, in, "read your balance", err)
	}
	if !claimed {
		// The store is the authority on the turnover hour, so the hint it
		// gives can never drift from the window the claim actually used.
		next := domain.WindowStart(now, s.Store.ResetHour(), false).Add(24 * time.Hour)
		return s.reply(ctx, in, "Already claimed today. Next claim <t:%d:R>. Balance: **%d** coins.", next.Unix(), coins)
	}
	return s.reply(ctx, in, "Claimed **+%d** coins. Balance: **%d** coins.", domain.Daily50Amount, coins)
}

// ---------------------------------------------------------------- betting ---

func (s *Service) bet(ctx context.Context, in ports.Interaction) error {
	switch in.Subcommand {
	case "place":
		amount, err := parseAmount(in.Options["amount"])
		if err != nil {
			return s.reply(ctx, in, "Enter a whole number of coins.")
		}
		return s.placeBet(ctx, in, in.Options["market"], in.Options["side"], amount)
	case "lock":
		return s.lockMarket(ctx, in, in.Options["market"])
	case "resolve":
		return s.resolveMarket(ctx, in, in.Options["market"], in.Options["outcome"])
	case "confirm":
		return s.confirmMarket(ctx, in, in.Options["market"])
	case "cancel":
		return s.cancelMarket(ctx, in, in.Options["market"])
	case "alerts":
		return s.alerts(ctx, in)
	case "records":
		return s.showRecords(ctx, in)
	case "prop":
		// The modal is the response; its submit carries the details.
		return nil
	}
	return s.reply(ctx, in, "Unknown bet action.")
}

func (s *Service) createProp(ctx context.Context, in ports.Interaction) error {
	title := strings.TrimSpace(in.Values["title"])
	first := strings.TrimSpace(in.Values["option_yes"])
	second := strings.TrimSpace(in.Values["option_no"])
	if title == "" || first == "" || second == "" {
		return s.reply(ctx, in, "A market needs a question and two options.")
	}
	if strings.EqualFold(first, second) {
		return s.reply(ctx, in, "The two options must be different.")
	}
	now := s.now()
	market := domain.Market{
		ID: in.ID, GuildID: s.GuildID, Title: title, CreatedBy: in.User.ID,
		WinLabel: first, LoseLabel: second,
	}
	if minutes, err := parseAmount(in.Values["locks_in"]); err == nil && minutes > 0 {
		market.LocksAt = now.Add(time.Duration(minutes) * time.Minute)
	}
	if err := market.Valid(); err != nil {
		return s.reply(ctx, in, "%s", err.Error())
	}
	err := s.Store.CreateMarket(ctx, domain.CreateMarketRequest{
		Market: market, ActorID: in.User.ID, RequestKey: "market:" + in.ID, Now: now,
	})
	if err != nil {
		return s.fail(ctx, in, "create the market", err)
	}
	if err := s.registerBoard(ctx, market.ID, now); err != nil {
		return s.fail(ctx, in, "register the market board", err)
	}
	if err := s.ProjectMarket(ctx, market.ID); err != nil {
		s.log("market %s created but its board is not posted yet: %v", market.ID, err)
		return s.reply(ctx, in, "Created market `%s`. Its board will appear shortly.", market.ID)
	}
	s.announceMarket(ctx, market.Title)
	return s.reply(ctx, in, "Created market `%s` — the board is in <#%s>.", market.ID, s.MarketChannelID)
}

func (s *Service) placeBet(ctx context.Context, in ports.Interaction, marketID, side string, amount int64) error {
	if marketID == "" || (side != domain.SideWin && side != domain.SideLose) {
		return s.reply(ctx, in, "Pick a market and a side.")
	}
	if amount <= 0 {
		return s.reply(ctx, in, "Bet a positive number of coins.")
	}
	if err := s.ensureWelcome(ctx, in.User.ID); err != nil {
		return s.fail(ctx, in, "open your account", err)
	}
	bet, err := s.Store.PlaceBet(ctx, domain.PlaceBetRequest{
		GuildID: s.GuildID, MarketID: marketID, UserID: in.User.ID, Side: side,
		Amount: amount, RequestKey: "bet:" + in.ID, Now: s.now(),
	})
	switch {
	case errors.Is(err, sqlite.ErrNotFound):
		return s.reply(ctx, in, "No such market.")
	case errors.Is(err, sqlite.ErrInsufficientFunds):
		return s.reply(ctx, in, "You do not have enough coins for that.")
	case errors.Is(err, sqlite.ErrConflict):
		return s.reply(ctx, in, "Betting is closed, or you are already on the other side.")
	case err != nil:
		return s.fail(ctx, in, "place your bet", err)
	}
	// A bet leaves the market's revision alone, so the board is marked dirty
	// explicitly: if this refresh fails, reconciliation still repairs it.
	if err := s.Store.TouchProjection(ctx, marketID, s.now()); err != nil {
		s.log("could not mark the board for market %s dirty: %v", marketID, err)
	}
	s.projectInBackground(marketID)
	market, err := s.Store.GetMarket(ctx, s.GuildID, marketID)
	if err != nil {
		return s.reply(ctx, in, "Bet placed. Your stake is **%d** coins.", bet.Stake)
	}
	return s.reply(ctx, in, "Bet placed on **%s**. Your stake is **%d** coins.", sideLabel(market, side), bet.Stake)
}

func (s *Service) lockMarket(ctx context.Context, in ports.Interaction, marketID string) error {
	if err := s.requireManager(ctx, in, marketID); err != nil {
		return s.reply(ctx, in, "%s", err.Error())
	}
	err := s.Store.LockMarket(ctx, domain.LockMarketRequest{
		GuildID: s.GuildID, MarketID: marketID, ActorID: in.User.ID,
		RequestKey: "lock:" + in.ID, Now: s.now(),
	})
	if errors.Is(err, sqlite.ErrConflict) {
		return s.reply(ctx, in, "That market is not open.")
	}
	if err != nil {
		return s.fail(ctx, in, "lock the market", err)
	}
	s.projectInBackground(marketID)
	return s.reply(ctx, in, "Locked market `%s`.", marketID)
}

// resolveMarket records the outcome. A resolver with no stake in the market is
// confirmed straight away; a resolver who stands to win from their own call
// leaves the market pending a second party.
func (s *Service) resolveMarket(ctx context.Context, in ports.Interaction, marketID, outcome string) error {
	if outcome != domain.SideWin && outcome != domain.SideLose {
		return s.reply(ctx, in, "Pick which side won.")
	}
	if err := s.requireManager(ctx, in, marketID); err != nil {
		return s.reply(ctx, in, "%s", err.Error())
	}
	now := s.now()
	err := s.Store.ResolveMarket(ctx, domain.ResolveMarketRequest{
		GuildID: s.GuildID, MarketID: marketID, ActorID: in.User.ID,
		WinningSide: outcome, RequestKey: "resolve:" + in.ID, Now: now,
	})
	if errors.Is(err, sqlite.ErrConflict) {
		return s.reply(ctx, in, "That market cannot be resolved right now.")
	}
	if errors.Is(err, sqlite.ErrNotFound) {
		return s.reply(ctx, in, "No such market.")
	}
	if err != nil {
		return s.fail(ctx, in, "resolve the market", err)
	}
	staked, err := s.Store.BetExists(ctx, marketID, in.User.ID)
	if err != nil {
		return s.fail(ctx, in, "check your stake in the market", err)
	}
	if staked {
		s.projectInBackground(marketID)
		return s.reply(ctx, in, "Recorded the outcome. You have a bet on this market, so someone else must confirm it.")
	}
	settlements, err := s.Store.ConfirmMarket(ctx, domain.ConfirmMarketRequest{
		GuildID: s.GuildID, MarketID: marketID, ActorID: systemActor,
		RequestKey: "confirm:auto:" + in.ID, Now: now,
	})
	if err != nil {
		s.projectInBackground(marketID)
		return s.fail(ctx, in, "settle the market", err)
	}
	s.projectInBackground(marketID)
	return s.reply(ctx, in, "Resolved and settled `%s`. %s", marketID, settlementSummary(settlements))
}

const systemActor = "system"

func (s *Service) confirmMarket(ctx context.Context, in ports.Interaction, marketID string) error {
	market, err := s.Store.GetMarket(ctx, s.GuildID, marketID)
	if errors.Is(err, sqlite.ErrNotFound) {
		return s.reply(ctx, in, "No such market.")
	}
	if err != nil {
		return s.fail(ctx, in, "read the market", err)
	}
	if market.State != domain.MarketPendingConfirmation {
		return s.reply(ctx, in, "That market is not waiting for confirmation.")
	}
	settlements, err := s.Store.ConfirmMarket(ctx, domain.ConfirmMarketRequest{
		GuildID: s.GuildID, MarketID: marketID, ActorID: in.User.ID,
		RequestKey: "confirm:" + in.ID, Now: s.now(),
	})
	if errors.Is(err, sqlite.ErrConflict) {
		return s.reply(ctx, in, "Someone other than whoever called the outcome has to confirm it.")
	}
	if err != nil {
		return s.fail(ctx, in, "confirm the market", err)
	}
	s.projectInBackground(marketID)
	return s.reply(ctx, in, "Confirmed `%s`. %s", marketID, settlementSummary(settlements))
}

func (s *Service) cancelMarket(ctx context.Context, in ports.Interaction, marketID string) error {
	if err := s.requireManager(ctx, in, marketID); err != nil {
		return s.reply(ctx, in, "%s", err.Error())
	}
	err := s.Store.CancelMarket(ctx, domain.CancelMarketRequest{
		GuildID: s.GuildID, MarketID: marketID, ActorID: in.User.ID,
		RequestKey: "cancel:" + in.ID, Now: s.now(),
	})
	if errors.Is(err, sqlite.ErrConflict) {
		return s.reply(ctx, in, "That market is already finished.")
	}
	if err != nil {
		return s.fail(ctx, in, "cancel the market", err)
	}
	s.projectInBackground(marketID)
	return s.reply(ctx, in, "Cancelled `%s` and refunded every stake.", marketID)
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
	if errors.Is(err, sqlite.ErrNotFound) {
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
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := s.ProjectMarket(ctx, marketID); err != nil {
			s.log("could not refresh the board for market %s: %v", marketID, err)
		}
	}()
}

func settlementSummary(settlements []domain.Settlement) string {
	if len(settlements) == 0 {
		return "Nobody had a bet on it."
	}
	winners, paid := 0, int64(0)
	for _, x := range settlements {
		if x.Won {
			winners++
			paid += x.Payout
		}
	}
	return fmt.Sprintf("%d of %d bettors won, %d coins paid out.", winners, len(settlements), paid)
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
