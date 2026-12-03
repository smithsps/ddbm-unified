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
	s.announceMarket(ctx, market.ID, "new market: **"+market.Title+"**")
	return s.reply(ctx, in, "Created market `%s` — the board is in <#%s>.", market.ID, s.MarketChannelID)
}

func closedBetText(m domain.Market) string {
	text := fmt.Sprintf("Betting on **%s** closed", m.Title)
	if !m.LocksAt.IsZero() {
		text += fmt.Sprintf(" <t:%d:R>", m.LocksAt.Unix())
	}
	return text + "."
}

func (s *Service) subjectCannotLose(ctx context.Context, m domain.Market, user, side string) (bool, error) {
	if side != domain.SideLose {
		return false, nil
	}
	if m.SubjectID == user {
		return true, nil
	}
	subjects, err := s.Store.RiotMarketSubjects(ctx, m.ID)
	if err != nil {
		return false, err
	}
	for _, subject := range subjects {
		if subject.DiscordUserID == user {
			return true, nil
		}
	}
	return false, nil
}

func otherSideText(m domain.Market, b domain.MarketBettor) string {
	label := sideLabel(m, b.Side)
	return fmt.Sprintf("You're already on **%s** with %d. You can add to %s, but you can't switch sides.", label, b.Stake, label)
}

func (s *Service) tryBet(ctx context.Context, user, marketID, side string, amount int64, key string) (domain.Bet, string, error) {
	var empty domain.Bet
	if marketID == "" || (side != domain.SideWin && side != domain.SideLose) {
		return empty, "Pick a market and a side.", nil
	}
	if amount <= 0 {
		return empty, "Bet a positive number of coins.", nil
	}
	if err := s.ensureWelcome(ctx, user); err != nil {
		return empty, "", err
	}
	m, err := s.Store.GetMarket(ctx, s.GuildID, marketID)
	if errors.Is(err, domain.ErrNotFound) {
		return empty, "No such market.", nil
	}
	if err != nil {
		return empty, "", err
	}
	blocked, err := s.subjectCannotLose(ctx, m, user, side)
	if err != nil {
		return empty, "", err
	}
	if blocked {
		return empty, "You can't bet Loss on your own game.", nil
	}
	bet, err := s.Store.PlaceBet(ctx, domain.PlaceBetRequest{GuildID: s.GuildID, MarketID: marketID, UserID: user, Side: side, Amount: amount, RequestKey: key, Now: s.now()})
	switch {
	case errors.Is(err, domain.ErrMarketClosed):
		return empty, closedBetText(m), nil
	case errors.Is(err, domain.ErrSideTaken):
		bettors, e := s.Store.MarketBettors(ctx, marketID)
		if e != nil {
			return empty, "", e
		}
		for _, b := range bettors {
			if b.UserID == user {
				return empty, otherSideText(m, b), nil
			}
		}
	case errors.Is(err, domain.ErrInsufficientFunds):
		balance, e := s.Store.Balance(ctx, s.GuildID, user)
		return empty, fmt.Sprintf("You have **%d** coins. Pick a smaller amount, or use Max bet.", balance), e
	}
	if err != nil {
		return empty, "", err
	}
	if err := s.Store.TouchProjection(ctx, marketID, s.now()); err != nil {
		s.log("mark board dirty: %v", err)
	}
	s.projectInBackground(marketID)
	return bet, "", nil
}

func (s *Service) placeBet(ctx context.Context, in ports.Interaction, marketID, side string, amount int64) error {
	if in.Kind == ports.InteractionModal {
		return s.betAndShowSlip(ctx, in, marketID, side, amount)
	}
	bet, text, err := s.tryBet(ctx, in.User.ID, marketID, side, amount, "bet:"+in.ID)
	if err != nil {
		return s.fail(ctx, in, "place your bet", err)
	}
	if text != "" {
		return s.reply(ctx, in, "%s", text)
	}
	m, err := s.Store.GetMarket(ctx, s.GuildID, marketID)
	if err != nil {
		return err
	}
	return s.reply(ctx, in, "Bet placed on **%s**. Your stake is **%d** coins.", sideLabel(m, side), bet.Stake)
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
