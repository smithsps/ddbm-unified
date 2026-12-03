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

func (s *Service) foldFinishedMarkets(ctx context.Context) error {
	s.projectionMu.Lock()
	defer s.projectionMu.Unlock()
	ids, err := s.Store.FoldableMarkets(ctx, s.GuildID, 25)
	if err != nil {
		return err
	}
	var failures error
	for _, id := range ids {
		e, err := s.rollupEntry(ctx, id)
		if err == nil {
			var nonce string
			nonce, err = discord.NewMarketNonce()
			if err == nil {
				_, err = s.Store.AppendRollupEntry(ctx, e, 3500, nonce, s.now())
			}
		}
		if err != nil {
			failures = errors.Join(failures, fmt.Errorf("fold market %s: %w", id, err))
		}
	}
	return failures
}
func (s *Service) rollupEntry(ctx context.Context, id string) (domain.RollupEntry, error) {
	e := domain.RollupEntry{MarketID: id, GuildID: s.GuildID, Day: domain.WindowStart(s.now(), s.Store.ResetHour(), false).Format("2006-01-02"), CreatedAt: s.now()}
	m, err := s.Store.GetMarket(ctx, s.GuildID, id)
	if err != nil {
		return e, err
	}
	win, lose, n, err := s.Store.MarketTotals(ctx, id)
	if err != nil {
		return e, err
	}
	e.Staked = win + lose
	payouts, err := s.Store.MarketPayouts(ctx, id)
	if err != nil {
		return e, err
	}
	var paid, maxPaid int64
	var top string
	for _, p := range payouts {
		paid += p.Payout
		if p.Payout > maxPaid {
			maxPaid = p.Payout
			top = p.DisplayName
			if top == "" {
				top = p.UserID
			}
		}
	}
	game, err := s.Store.GetRiotMarket(ctx, id)
	league := err == nil
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return e, err
	}
	title := m.Title
	var subjects []domain.RiotSubject
	if league {
		subjects, err = s.Store.RiotMarketSubjects(ctx, id)
		if err != nil {
			return e, err
		}
		if len(subjects) > 0 {
			title = subjectNames(subjects)
		}
	}
	bets := ""
	if n > 0 {
		bets = fmt.Sprintf(" · %s · %d paid", plural(n, "bet"), paid)
		if maxPaid > 0 {
			bets += fmt.Sprintf(" · top %s %d", top, maxPaid)
		}
	}
	if m.State == domain.MarketCanceled {
		e.Text = fmt.Sprintf("↩️ **%s** · refunded", title)
		if n > 0 {
			e.Text += " · " + plural(n, "bet")
		}
	} else if league {
		icon, result := "✅", "won"
		if m.WinningSide == domain.SideLose {
			icon, result = "❌", "lost"
		}
		var cells []string
		for _, subject := range subjects {
			if s.Champions != nil {
				cells = append(cells, s.championCell(ctx, subject.ChampionID))
			}
		}
		who := "**" + title + "**"
		if len(cells) > 0 {
			who += " " + strings.Join(cells, " ")
		}
		e.Text = fmt.Sprintf("%s %s %s%s%s", icon, who, result, gameTiming(game), bets)
	} else {
		e.Text = fmt.Sprintf("✅ **%s** → %s%s", title, sideLabel(m, m.WinningSide), bets)
	}
	next, err := s.Store.GetNextGameMarket(ctx, id)
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return e, err
	}
	if next.State == domain.NextGameExpired {
		e.Text = fmt.Sprintf("↩️ **%s** · no game within 12 hours · %s refunded", m.Title, plural(n, "bet"))
	}
	if next.State == domain.NextGameBound {
		e.Text += " · next-game bet"
	}
	if league && len(subjects) > 0 {
		participants, err := s.Store.RiotMarketParticipants(ctx, id)
		if err != nil {
			return e, err
		}
		var allies, enemies []domain.RiotParticipant
		for _, p := range participants {
			if p.TeamID == subjects[0].TeamID {
				allies = append(allies, p)
			} else {
				enemies = append(enemies, p)
			}
		}
		if s.Champions != nil {
			// Subtext shrinks the comps so the result line above carries the entry.
			e.Text += "\n-# " + strings.Join(s.teamCells(ctx, allies), " ") + "  vs  " + strings.Join(s.teamCells(ctx, enemies), " ")
		}
	}
	return e, nil
}

// gameTiming shows when a game started, in each reader's own timezone, and how
// long it ran. Either half is left out when the poller never recorded it.
func gameTiming(g domain.RiotMarket) string {
	if g.GameStartedAt.IsZero() {
		return ""
	}
	text := fmt.Sprintf(" · <t:%d:t>", g.GameStartedAt.Unix())
	if g.GameEndedAt.After(g.GameStartedAt) {
		text += fmt.Sprintf(" · %dm", int(g.GameEndedAt.Sub(g.GameStartedAt).Round(time.Minute)/time.Minute))
	}
	return text
}

func plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

func (s *Service) projectRollups(ctx context.Context) error {
	s.projectionMu.Lock()
	defer s.projectionMu.Unlock()
	pending, err := s.Store.PendingRollups(ctx, s.GuildID, s.now(), 25)
	if err != nil {
		return err
	}
	var failures error
	for _, p := range pending {
		if err := s.projectRollup(ctx, p); err != nil {
			failures = errors.Join(failures, err)
		}
	}
	return failures
}
func (s *Service) projectRollup(ctx context.Context, p domain.RollupProjection) error {
	entries, err := s.Store.RollupEntries(ctx, p.GuildID, p.Day, p.Part)
	if err != nil {
		return err
	}
	day, err := time.Parse("2006-01-02", p.Day)
	if err != nil {
		return err
	}
	r := discord.DailyRollup{Nonce: p.Nonce, DayLabel: day.Format("Monday 2 Jan"), Part: p.Part}
	// Read entries may include a concurrent append; only acknowledge the snapshot revision.
	for _, e := range entries {
		if e.FoldedRevision <= p.Revision {
			r.Entries = append(r.Entries, e.Text)
			r.Markets++
			r.Staked += e.Staked
		}
	}
	message := discord.RenderDailyRollup(r)
	if p.MessageID == "" {
		var ref ports.MessageRef
		ref, err = s.Discord.CreateMessage(ctx, p.ChannelID, message)
		if err == nil {
			p.MessageID = ref.MessageID
		}
	} else {
		err = s.Discord.EditMessage(ctx, ports.MessageRef{ChannelID: p.ChannelID, MessageID: p.MessageID}, message)
		if errors.Is(err, ports.ErrNotFound) {
			return errors.Join(err, s.Store.ResetRollupProjection(ctx, p.GuildID, p.Day, p.Part, s.now()))
		}
	}
	if err != nil {
		p.Attempt++
		p.Status = "error"
		p.LastError = err.Error()
		p.NextRetryAt = s.now().Add(projectionBackoff(p.Attempt))
		return errors.Join(err, s.Store.UpdateRollupProjection(ctx, p, s.now()))
	}
	p.AppliedRevision = p.Revision
	p.Status = "ok"
	p.Attempt = 0
	p.LastError = ""
	p.NextRetryAt = time.Time{}
	return s.Store.UpdateRollupProjection(ctx, p, s.now())
}
func (s *Service) removeFoldedBoards(ctx context.Context) error {
	s.projectionMu.Lock()
	defer s.projectionMu.Unlock()
	ids, err := s.Store.RollupEntriesAwaitingRemoval(ctx, s.GuildID)
	if err != nil {
		return err
	}
	var failures error
	for _, id := range ids {
		if err := s.removeFoldedBoard(ctx, id); err != nil {
			failures = errors.Join(failures, err)
		}
	}
	return failures
}
func (s *Service) removeFoldedBoard(ctx context.Context, id string) error {
	p, err := s.Store.GetMarketProjection(ctx, id)
	if err != nil {
		return err
	}
	if p.MessageID != "" {
		if err := s.Discord.DeleteMessage(ctx, ports.MessageRef{ChannelID: p.ChannelID, MessageID: p.MessageID}); err != nil && !errors.Is(err, ports.ErrNotFound) {
			return err
		}
	}
	pings, err := s.Store.MarketPings(ctx, id)
	if err != nil {
		return err
	}
	for _, p := range pings {
		if err := s.Discord.DeleteMessage(ctx, ports.MessageRef{ChannelID: p.ChannelID, MessageID: p.MessageID}); err != nil && !errors.Is(err, ports.ErrNotFound) {
			return err
		}
	}
	// Clear ping refs first so a storage failure keeps this entry eligible for repair.
	if err := s.Store.DeleteMarketPings(ctx, id); err != nil {
		return err
	}
	return s.Store.MarkBoardRemoved(ctx, id)
}
