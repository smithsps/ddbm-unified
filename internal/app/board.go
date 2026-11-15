package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/smithsps/ddbm-unified/internal/discord"
	"github.com/smithsps/ddbm-unified/internal/domain"
	"github.com/smithsps/ddbm-unified/internal/ports"
)

// projectionBackoff is deliberately coarse. A board that cannot be published
// is a Discord problem, and retrying it faster does not fix Discord.
func projectionBackoff(attempt int) time.Duration {
	d := time.Duration(1<<min(attempt, 6)) * 30 * time.Second
	if d > 30*time.Minute {
		d = 30 * time.Minute
	}
	return d
}

// registerBoard records where a new market's board will live. The nonce is
// generated once, here, and every later button on that board carries it.
func (s *Service) registerBoard(ctx context.Context, marketID string, at time.Time) error {
	nonce, err := discord.NewMarketNonce()
	if err != nil {
		return err
	}
	return s.Store.ClaimMarketProjection(ctx, domain.MarketProjection{
		MarketID: marketID, ChannelID: s.MarketChannelID, Nonce: nonce, DesiredRevision: 1,
	}, at)
}

// ProjectMarket publishes the current state of one market to its Discord
// board, creating the message the first time and editing it afterwards. It is
// safe to call repeatedly: the stored applied revision and the create nonce
// make a duplicate post impossible.
func (s *Service) ProjectMarket(ctx context.Context, marketID string) error {
	s.projectionMu.Lock()
	defer s.projectionMu.Unlock()
	projection, err := s.Store.GetMarketProjection(ctx, marketID)
	if err != nil {
		return err
	}
	if projection.Status == "folded" {
		return nil
	}
	market, err := s.Store.GetMarket(ctx, s.GuildID, marketID)
	if err != nil {
		return err
	}
	win, lose, _, err := s.Store.MarketTotals(ctx, marketID)
	if err != nil {
		return err
	}
	bettors, err := s.Store.MarketBettors(ctx, marketID)
	if err != nil {
		return err
	}
	payouts, err := s.Store.MarketPayouts(ctx, marketID)
	if err != nil {
		return err
	}
	thumbnailURL, playingSummary, lineupSummary, err := s.championDisplay(ctx, marketID)
	if err != nil {
		return err
	}
	identity := discord.MarketIdentity{MarketID: marketID, Nonce: projection.Nonce}
	board := discord.MarketBoard{
		Identity:      identity,
		ShowAlerts:    s.AlertRoleID != "",
		Title:         market.Title,
		FirstLabel:    market.WinLabel,
		SecondLabel:   market.LoseLabel,
		FirstStake:    win,
		SecondStake:   lose,
		State:         discord.MarketState(market.State),
		LocksAt:       market.LocksAt,
		ResolvedSide:  sideLabel(market, market.WinningSide),
		BettorSummary: bettorSummary(bettors),
		PayoutSummary: payoutSummary(payouts),
		Condensed:     market.State != domain.MarketOpen && len(bettors) == 0,
		ThumbnailURL:  thumbnailURL, PlayingSummary: playingSummary, LineupSummary: lineupSummary,
	}
	riotMarket, riotErr := s.Store.GetRiotMarket(ctx, marketID)
	if riotErr != nil && !errors.Is(riotErr, domain.ErrNotFound) {
		return riotErr
	}
	if riotMarket.State == domain.RiotAbandoned {
		board.Description = "Riot never reported a result. An admin needs to resolve this."
	}
	if riotMarket.State == domain.RiotWatching && market.State == domain.MarketLocked {
		subjects, err := s.Store.RiotMarketSubjects(ctx, marketID)
		if err != nil {
			return err
		}
		for _, subject := range subjects {
			name := subject.DisplayName
			if name == "" {
				name = subject.DiscordUserID
			}
			board.NextGame = append(board.NextGame, discord.NextGameTarget{UserID: subject.DiscordUserID, Name: name})
		}
	}
	next, err := s.Store.GetNextGameMarket(ctx, marketID)
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return err
	}
	if next.State == domain.NextGameWaiting {
		board.ThumbnailURL = ""
		board.Description = fmt.Sprintf("Waiting for %s to start a game · refunded <t:%d:t> if no game starts", next.SubjectName, next.ExpiresAt.Unix())
	}
	boards := discord.MarketBoards{Discord: s.Discord}
	now := s.now()
	updated := projection
	if projection.MessageID == "" {
		ref, createErr := boards.Create(ctx, projection.ChannelID, board)
		if createErr != nil {
			return s.failProjection(ctx, projection, createErr, now)
		}
		updated.MessageID = ref.MessageID
	} else {
		ref := ports.MessageRef{ChannelID: projection.ChannelID, MessageID: projection.MessageID}
		if editErr := boards.Edit(ctx, ref, board); editErr != nil {
			// A board that Discord no longer has is republished on the next
			// pass rather than retried forever against a dead message ID.
			if errors.Is(editErr, ports.ErrNotFound) {
				if resetErr := s.Store.ResetProjection(ctx, marketID, now); resetErr != nil {
					return resetErr
				}
				return editErr
			}
			return s.failProjection(ctx, projection, editErr, now)
		}
	}
	updated.Status = "ok"
	updated.LastError = ""
	updated.Attempt = 0
	updated.AppliedRevision = market.Revision
	updated.NextRetryAt = time.Time{}
	return s.Store.UpdateMarketProjection(ctx, updated, now)
}

func (s *Service) failProjection(ctx context.Context, p domain.MarketProjection, cause error, at time.Time) error {
	p.Attempt++
	p.Status = "error"
	p.LastError = cause.Error()
	p.NextRetryAt = at.Add(projectionBackoff(p.Attempt))
	if err := s.Store.UpdateMarketProjection(ctx, p, at); err != nil {
		return err
	}
	return cause
}

// Reconcile is the whole background loop: lock markets whose time has come,
// then push every board that is missing or behind. It replaces the Elixir
// app's job framework for this reduced scope.
func (s *Service) Reconcile(ctx context.Context) error {
	now := s.now()
	locked, err := s.Store.LockDueMarkets(ctx, s.GuildID, now)
	if err != nil {
		return fmt.Errorf("lock due markets: %w", err)
	}
	if locked > 0 {
		s.log("locked %d market(s) whose betting window closed", locked)
	}
	var failures error
	failures = errors.Join(failures, s.expireNextGames(ctx))
	failures = errors.Join(failures, s.foldFinishedMarkets(ctx))
	failures = errors.Join(failures, s.projectRollups(ctx))
	failures = errors.Join(failures, s.removeFoldedBoards(ctx))
	pending, err := s.Store.PendingProjections(ctx, s.GuildID, now, 25)
	if err != nil {
		return errors.Join(failures, fmt.Errorf("list pending market boards: %w", err))
	}
	for _, p := range pending {
		if err := s.ProjectMarket(ctx, p.MarketID); err != nil {
			failures = errors.Join(failures, fmt.Errorf("project market %s: %w", p.MarketID, err))
		}
	}
	// The social side effects are independent of the boards: a Discord failure
	// in one must not stop the others from being repaired this pass.
	failures = errors.Join(failures, s.reconcileRoleMenus(ctx))
	failures = errors.Join(failures, s.reconcileAlerts(ctx))
	failures = errors.Join(failures, s.RecalculateRecords(ctx))
	failures = errors.Join(failures, s.SweepVoiceRooms(ctx))
	return failures
}

func sideLabel(m domain.Market, side string) string {
	switch side {
	case domain.SideWin:
		return m.WinLabel
	case domain.SideLose:
		return m.LoseLabel
	default:
		return ""
	}
}

func bettorSummary(bettors []domain.MarketBettor) string {
	if len(bettors) == 0 {
		return "No bets yet"
	}
	bySide := map[string][]string{domain.SideWin: {}, domain.SideLose: {}}
	for _, bettor := range bettors {
		name := bettor.DisplayName
		if name == "" {
			name = bettor.UserID
		}
		bySide[bettor.Side] = append(bySide[bettor.Side], fmt.Sprintf("%s (%d)", name, bettor.Stake))
	}
	lines := make([]string, 0, 2)
	if entries := bySide[domain.SideWin]; len(entries) > 0 {
		lines = append(lines, "Win: "+strings.Join(entries, ", "))
	}
	if entries := bySide[domain.SideLose]; len(entries) > 0 {
		lines = append(lines, "Loss: "+strings.Join(entries, ", "))
	}
	return strings.Join(lines, "\n")
}

func payoutSummary(payouts []domain.MarketPayout) string {
	entries := make([]string, 0, len(payouts))
	for _, payout := range payouts {
		name := payout.DisplayName
		if name == "" {
			name = payout.UserID
		}
		entries = append(entries, fmt.Sprintf("%s (%d)", name, payout.Payout))
	}
	return strings.Join(entries, ", ")
}
