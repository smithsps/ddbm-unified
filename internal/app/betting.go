package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/smithsps/ddbm-unified/internal/domain"
	"github.com/smithsps/ddbm-unified/internal/ports"
)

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
	case errors.Is(err, domain.ErrNotFound):
		return s.reply(ctx, in, "No such market.")
	case errors.Is(err, domain.ErrInsufficientFunds):
		return s.reply(ctx, in, "You do not have enough coins for that.")
	case errors.Is(err, domain.ErrConflict):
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
	if errors.Is(err, domain.ErrConflict) {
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
	if errors.Is(err, domain.ErrConflict) {
		return s.reply(ctx, in, "That market cannot be resolved right now.")
	}
	if errors.Is(err, domain.ErrNotFound) {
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
	if errors.Is(err, domain.ErrNotFound) {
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
	if errors.Is(err, domain.ErrConflict) {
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
	if errors.Is(err, domain.ErrConflict) {
		return s.reply(ctx, in, "That market is already finished.")
	}
	if err != nil {
		return s.fail(ctx, in, "cancel the market", err)
	}
	s.projectInBackground(marketID)
	return s.reply(ctx, in, "Cancelled `%s` and refunded every stake.", marketID)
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
