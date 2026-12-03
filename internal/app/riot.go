package app

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/smithsps/ddbm-unified/internal/domain"
	"github.com/smithsps/ddbm-unified/internal/riot"
)

// riotResolver and riotConfirmer are the audited actors for an automatically
// settled market. They are deliberately different: the store refuses a
// confirmation from whoever called the outcome, and that rule should hold for
// machine settlement too.
const (
	riotResolver  = "riot"
	riotConfirmer = systemActor
)

// RiotPoller runs League auto-betting: it opens a market when a watched member
// starts a game, follows the game until it ends, and settles from the match
// result. It is nil-safe to omit entirely when no API key is configured.
type RiotPoller struct {
	Service *Service
	API     riot.API

	// Queues are the League queue IDs worth betting on (ranked solo/flex,
	// normals, clash by default).
	Queues     []int
	WatchLimit int

	// DiscoveryInterval paces the per-account spectator poll, TrackingInterval
	// the "is it still going" poll, and ResultInterval the post-game result
	// poll.
	DiscoveryInterval, TrackingInterval, ResultInterval time.Duration
	// BettingWindow is how long betting stays open after the game starts, and
	// doubles as the age limit for opening a market at all: a game already
	// past it is too far along to bet on.
	BettingWindow time.Duration
	// RemakeMinimum is the game length below which stakes are refunded.
	RemakeMinimum time.Duration
	// ResultTimeout is how long to wait for a result before giving up and
	// asking a human to settle the market.
	ResultTimeout time.Duration
}

// NewRiotPoller applies the defaults ported from the Elixir app.
func NewRiotPoller(service *Service, api riot.API, queues []int, watchLimit int) *RiotPoller {
	if len(queues) == 0 {
		queues = []int{420, 440, 400, 490, 710}
	}
	if watchLimit <= 0 {
		watchLimit = 40
	}
	return &RiotPoller{
		Service: service, API: api, Queues: queues, WatchLimit: watchLimit,
		DiscoveryInterval: 60 * time.Second,
		TrackingInterval:  120 * time.Second,
		ResultInterval:    120 * time.Second,
		BettingWindow:     5 * time.Minute,
		RemakeMinimum:     5 * time.Minute,
		ResultTimeout:     45 * time.Minute,
	}
}

// Tick runs one polling cycle in priority order: settle finished games first,
// then follow live ones, and only then spend rate limit discovering new ones.
func (p *RiotPoller) Tick(ctx context.Context) error {
	if p == nil || p.API == nil {
		return nil
	}
	var failures error
	if err := p.settleFinished(ctx); err != nil {
		failures = errors.Join(failures, err)
	}
	if err := p.trackLive(ctx); err != nil {
		failures = errors.Join(failures, err)
	}
	if err := p.discover(ctx); err != nil {
		failures = errors.Join(failures, err)
	}
	return failures
}

func (p *RiotPoller) store() Store           { return p.Service.Store }
func (p *RiotPoller) now() time.Time         { return p.Service.now() }
func (p *RiotPoller) guild() string          { return p.Service.GuildID }
func (p *RiotPoller) log(f string, a ...any) { p.Service.log(f, a...) }

// ------------------------------------------------------------- settlement ---

func (p *RiotPoller) settleFinished(ctx context.Context) error {
	markets, err := p.store().DueRiotMarkets(ctx, domain.RiotAwaiting, p.now(), 10)
	if err != nil {
		return fmt.Errorf("list Riot markets awaiting a result: %w", err)
	}
	var failures error
	for _, market := range markets {
		if err := p.settleOne(ctx, market); err != nil {
			failures = errors.Join(failures, fmt.Errorf("settle %s: %w", market.MarketID, err))
		}
	}
	return failures
}

func (p *RiotPoller) settleOne(ctx context.Context, tracked domain.RiotMarket) error {
	now := p.now()
	match, err := p.API.Match(ctx, tracked.MatchID, tracked.RegionalRoute)
	var limited riot.RateLimitError
	switch {
	case errors.As(err, &limited):
		return p.store().ScheduleRiotPoll(ctx, tracked.MarketID, now.Add(limited.RetryAfter), "rate limited")
	case errors.Is(err, riot.ErrNotFound):
		return p.rescheduleOrAbandon(ctx, tracked, "the match has not appeared in the Riot API yet")
	case err != nil:
		return p.store().ScheduleRiotPoll(ctx, tracked.MarketID, now.Add(p.ResultInterval), err.Error())
	}
	if match.Remake(p.RemakeMinimum) {
		return p.cancelAsRemake(ctx, tracked)
	}
	subjects, err := p.store().RiotMarketSubjects(ctx, tracked.MarketID)
	if err != nil {
		return err
	}
	puuids := []string{tracked.SubjectPUUID}
	for _, subject := range subjects {
		puuids = append(puuids, subject.PUUID)
	}
	won, found := match.Result(puuids...)
	if !found {
		// The match exists but nobody we track played in it: that is a mis-
		// attached game, not a late result, so it waits for the same timeout.
		return p.rescheduleOrAbandon(ctx, tracked, "no tracked member played in the match Riot returned")
	}
	// The poller only notices a game is gone minutes after it ends, and the
	// spectator never says who played where; the match record has both.
	players := make([]domain.RiotParticipant, 0, len(match.Participants))
	for _, mp := range match.Participants {
		players = append(players, domain.RiotParticipant{ChampionID: mp.ChampionID, TeamID: mp.TeamID, Position: mp.Position})
	}
	if err := p.store().RecordRiotMatch(ctx, tracked.MarketID, match.EndedAt, players); err != nil {
		return err
	}
	side := domain.SideLose
	if won {
		side = domain.SideWin
	}
	key := "riot:resolve:" + tracked.MatchID
	err = p.store().ResolveMarket(ctx, domain.ResolveMarketRequest{
		GuildID: p.guild(), MarketID: tracked.MarketID, ActorID: riotResolver,
		WinningSide: side, RequestKey: key, Now: now,
	})
	if err != nil && !errors.Is(err, domain.ErrConflict) {
		return err
	}
	settlements, err := p.store().ConfirmMarket(ctx, domain.ConfirmMarketRequest{
		GuildID: p.guild(), MarketID: tracked.MarketID, ActorID: riotConfirmer,
		RequestKey: "riot:confirm:" + tracked.MatchID, Now: now,
	})
	if err != nil {
		// A market a human already settled is not an error worth retrying.
		if errors.Is(err, domain.ErrConflict) {
			return p.store().AdvanceRiotMarket(ctx, tracked.MarketID, domain.RiotSettled, now, time.Time{})
		}
		return err
	}
	if err := p.store().AdvanceRiotMarket(ctx, tracked.MarketID, domain.RiotSettled, now, time.Time{}); err != nil {
		return err
	}
	p.log("settled League market %s (%s): %s", tracked.MarketID, tracked.MatchID, settlementSummary(settlements))
	return p.Service.ProjectMarket(ctx, tracked.MarketID)
}

func (p *RiotPoller) cancelAsRemake(ctx context.Context, tracked domain.RiotMarket) error {
	now := p.now()
	err := p.store().CancelMarket(ctx, domain.CancelMarketRequest{
		GuildID: p.guild(), MarketID: tracked.MarketID, ActorID: systemActor,
		RequestKey: "riot:remake:" + tracked.MatchID, Now: now,
	})
	if err != nil && !errors.Is(err, domain.ErrConflict) {
		return err
	}
	if err := p.store().AdvanceRiotMarket(ctx, tracked.MarketID, domain.RiotSettled, now, time.Time{}); err != nil {
		return err
	}
	p.log("refunded League market %s: %s was a remake", tracked.MarketID, tracked.MatchID)
	return p.Service.ProjectMarket(ctx, tracked.MarketID)
}

// rescheduleOrAbandon keeps waiting for a result until the timeout, then hands
// the market to a human rather than guessing an outcome or refunding a game
// that really happened.
func (p *RiotPoller) rescheduleOrAbandon(ctx context.Context, tracked domain.RiotMarket, reason string) error {
	now := p.now()
	anchor := tracked.GameEndedAt
	if anchor.IsZero() {
		anchor = tracked.CreatedAt
	}
	if !anchor.IsZero() && now.Sub(anchor) < p.ResultTimeout {
		return p.store().ScheduleRiotPoll(ctx, tracked.MarketID, now.Add(p.ResultInterval), reason)
	}
	if err := p.store().AdvanceRiotMarket(ctx, tracked.MarketID, domain.RiotAbandoned, now, time.Time{}); err != nil {
		return err
	}
	p.log("gave up on League market %s (%s): %s", tracked.MarketID, tracked.MatchID, reason)
	return p.store().TouchProjection(ctx, tracked.MarketID, now)
}

// --------------------------------------------------------------- tracking ---

func (p *RiotPoller) trackLive(ctx context.Context) error {
	markets, err := p.store().DueRiotMarkets(ctx, domain.RiotWatching, p.now(), 10)
	if err != nil {
		return fmt.Errorf("list live Riot markets: %w", err)
	}
	var failures error
	for _, market := range markets {
		if err := p.trackOne(ctx, market); err != nil {
			failures = errors.Join(failures, fmt.Errorf("track %s: %w", market.MarketID, err))
		}
	}
	return failures
}

func (p *RiotPoller) trackOne(ctx context.Context, tracked domain.RiotMarket) error {
	now := p.now()
	subjects, err := p.store().RiotMarketSubjects(ctx, tracked.MarketID)
	if err != nil {
		return err
	}
	if len(subjects) == 0 {
		subjects = []domain.RiotSubject{{PUUID: tracked.SubjectPUUID, PlatformID: tracked.PlatformID}}
	}
	live, conclusive := false, false
	var lastErr error
	for _, subject := range subjects {
		game, err := p.API.ActiveGame(ctx, subject.PUUID, subject.PlatformID)
		var limited riot.RateLimitError
		switch {
		case errors.As(err, &limited):
			return p.store().ScheduleRiotPoll(ctx, tracked.MarketID, now.Add(limited.RetryAfter), "rate limited")
		case errors.Is(err, riot.ErrNotFound):
			// Not in any game: that is real evidence this one ended.
			conclusive = true
		case err != nil:
			lastErr = err
		case game.GameID == tracked.GameID:
			live = true
		default:
			// In a different game, so the tracked one is over.
			conclusive = true
		}
		if live {
			break
		}
	}
	switch {
	case live:
		return p.store().RecordTrackingPoll(ctx, tracked.MarketID, 0, now.Add(p.TrackingInterval))
	case !conclusive:
		// Every poll failed, so nothing has been learned: retry rather than
		// count an outage as evidence the game ended.
		reason := "spectator poll was inconclusive"
		if lastErr != nil {
			reason = lastErr.Error()
		}
		return p.store().ScheduleRiotPoll(ctx, tracked.MarketID, now.Add(p.TrackingInterval), reason)
	}
	misses := tracked.TrackingMisses + 1
	if misses < 2 {
		// One miss can be Riot's spectator data lagging; two in a row is a
		// finished game.
		return p.store().RecordTrackingPoll(ctx, tracked.MarketID, misses, now.Add(p.TrackingInterval))
	}
	if err := p.store().AdvanceRiotMarket(ctx, tracked.MarketID, domain.RiotAwaiting, now, now); err != nil {
		return err
	}
	p.log("League game %s ended; awaiting the result", tracked.MatchID)
	return nil
}

// -------------------------------------------------------------- discovery ---

func (p *RiotPoller) discover(ctx context.Context) error {
	now := p.now()
	watched, err := p.store().ListRiotAccounts(ctx, p.guild())
	if err != nil {
		return fmt.Errorf("list Riot accounts: %w", err)
	}
	index := map[string]domain.RiotAccount{}
	for _, account := range watched {
		if account.AutoWatch {
			index[account.PUUID] = account
		}
	}
	due, err := p.store().DueRiotAccounts(ctx, p.guild(), now, p.WatchLimit)
	if err != nil {
		return fmt.Errorf("list due Riot accounts: %w", err)
	}
	var failures error
	for i, account := range due {
		game, err := p.API.ActiveGame(ctx, account.PUUID, account.PlatformID)
		var limited riot.RateLimitError
		switch {
		case errors.As(err, &limited):
			if limited.KeyLimit() {
				p.log("Riot key rate limit (%s); pausing discovery for %s", limited.Type, limited.RetryAfter)
				if err := p.store().DeferRiotAccount(ctx, p.guild(), account.PUUID, now.Add(limited.RetryAfter)); err != nil {
					failures = errors.Join(failures, err)
				}
			} else {
				p.log("Riot service rate limit; ended discovery after %d of %d accounts", i+1, len(due))
				if err := p.store().RecordRiotPoll(ctx, p.guild(), account.PUUID, "rate limited", err.Error(), now, now.Add(p.DiscoveryInterval)); err != nil {
					failures = errors.Join(failures, err)
				}
			}
			return failures
		case errors.Is(err, riot.ErrNotFound):
			err = p.store().RecordRiotPoll(ctx, p.guild(), account.PUUID, "idle", "", now, now.Add(p.DiscoveryInterval))
			if err != nil {
				failures = errors.Join(failures, err)
			}
		case err != nil:
			if err := p.store().RecordRiotPoll(ctx, p.guild(), account.PUUID, "error", err.Error(), now, now.Add(p.DiscoveryInterval)); err != nil {
				failures = errors.Join(failures, err)
			}
		default:
			if err := p.store().RecordRiotPoll(ctx, p.guild(), account.PUUID, "live", "", now, now.Add(p.DiscoveryInterval)); err != nil {
				failures = errors.Join(failures, err)
			}
			listed := false
			for _, participant := range game.Participants {
				if participant.PUUID == account.PUUID {
					listed = true
					break
				}
			}
			if !listed {
				p.log("League game %s for %s does not list them (anonymous?); skipped", game.MatchID, accountName(account))
				continue
			}
			if err := p.maybeOpenMarket(ctx, game, index); err != nil {
				failures = errors.Join(failures, fmt.Errorf("open market for %s: %w", game.MatchID, err))
			}
		}
	}
	return failures
}

// maybeOpenMarket applies the rules for whether a live game is worth a market:
// a bettable queue, still early enough to bet on, at least one tracked member
// in it, and nobody tracked on both teams.
func (p *RiotPoller) maybeOpenMarket(ctx context.Context, game riot.LiveGame, index map[string]domain.RiotAccount) error {
	now := p.now()
	if !p.queueAllowed(game.QueueID) || game.StartedAt.IsZero() {
		return nil
	}
	if !now.Before(game.StartedAt.Add(p.BettingWindow)) {
		return nil
	}
	subjects := []domain.RiotSubject{}
	teams := map[int]bool{}
	seen := map[string]bool{}
	for _, participant := range game.Participants {
		account, ok := index[participant.PUUID]
		if !ok || seen[account.DiscordUserID] {
			continue
		}
		seen[account.DiscordUserID] = true
		teams[participant.TeamID] = true
		subjects = append(subjects, domain.RiotSubject{
			PUUID: account.PUUID, DiscordUserID: account.DiscordUserID,
			DisplayName: accountName(account), PlatformID: account.PlatformID, TeamID: participant.TeamID, ChampionID: participant.ChampionID,
		})
	}
	if len(subjects) == 0 {
		return nil
	}
	if len(teams) > 1 {
		p.log("skipping League game %s: tracked members are on opposing teams", game.MatchID)
		return nil
	}
	marketID := "lol-" + game.MatchID
	market := domain.Market{
		ID: marketID, GuildID: p.guild(), Title: "Will " + subjectNames(subjects) + " win?",
		CreatedBy: systemActor, SubjectID: subjects[0].DiscordUserID,
		WinLabel: "Win", LoseLabel: "Loss",
		LocksAt: game.StartedAt.Add(p.BettingWindow),
	}
	participants := make([]domain.RiotParticipant, 0, len(game.Participants))
	for _, participant := range game.Participants {
		participants = append(participants, domain.RiotParticipant{ChampionID: participant.ChampionID, TeamID: participant.TeamID, Spell1ID: participant.Spell1ID, Spell2ID: participant.Spell2ID})
	}
	tracked := domain.RiotMarket{
		GameID: game.GameID, MatchID: game.MatchID, PlatformID: game.PlatformID,
		RegionalRoute: riot.RegionalRoute(game.PlatformID), SubjectPUUID: subjects[0].PUUID,
		GameStartedAt: game.StartedAt, NextPollAt: now.Add(p.TrackingInterval),
	}
	users := make([]string, 0, len(subjects))
	for _, subject := range subjects {
		users = append(users, subject.DiscordUserID)
	}
	waiting, err := p.store().WaitingNextGameMarkets(ctx, p.guild(), users)
	if err != nil {
		return err
	}
	if len(waiting) > 0 {
		bound := waiting[0]
		err = p.store().BindNextGameMarket(ctx, bound.MarketID, market.Title, market.LocksAt, tracked, subjects, participants, systemActor, "riot:bind:"+game.MatchID, now)
		if errors.Is(err, domain.ErrConflict) {
			return nil
		}
		if err != nil {
			return err
		}
		var failures error
		for _, other := range waiting[1:] {
			err := p.store().CancelMarket(ctx, domain.CancelMarketRequest{GuildID: p.guild(), MarketID: other.MarketID, ActorID: systemActor, RequestKey: "nextgame:shared:" + other.MarketID, Now: now, NextGameState: domain.NextGameCanceled})

			failures = errors.Join(failures, err)
		}
		if _, err := p.store().GetMarketProjection(ctx, bound.MarketID); errors.Is(err, domain.ErrNotFound) {
			if err := p.Service.registerBoard(ctx, bound.MarketID, now); err != nil {
				return errors.Join(failures, err)
			}
		} else if err != nil {
			return errors.Join(failures, err)
		}
		if err := p.Service.ProjectMarket(ctx, bound.MarketID); err != nil {
			return errors.Join(failures, err)
		}
		p.Service.announceMarket(ctx, bound.MarketID, bound.SubjectName+"'s next game started: **"+market.Title+"**")
		return failures
	}
	err = p.store().CreateRiotMarket(ctx, domain.CreateMarketRequest{
		Market: market, ActorID: systemActor, RequestKey: "riot:open:" + game.MatchID, Now: now,
	}, tracked, subjects, participants)
	if errors.Is(err, domain.ErrConflict) {
		return nil // Another pass already opened this game.
	}
	if err != nil {
		return err
	}
	if err := p.Service.registerBoard(ctx, marketID, now); err != nil {
		return err
	}
	p.log("opened League market %s for %s", marketID, game.MatchID)
	if err := p.Service.ProjectMarket(ctx, marketID); err != nil {
		return err
	}
	p.Service.announceMarket(ctx, market.ID, "new market: **"+market.Title+"**")
	return nil
}

func (p *RiotPoller) queueAllowed(queueID int) bool {
	for _, allowed := range p.Queues {
		if allowed == queueID {
			return true
		}
	}
	return false
}

func accountName(a domain.RiotAccount) string {
	if a.DisplayName != "" {
		return a.DisplayName
	}
	if a.GameName != "" {
		return a.GameName
	}
	return a.DiscordUserID
}

func subjectNames(subjects []domain.RiotSubject) string {
	names := make([]string, 0, len(subjects))
	for _, subject := range subjects {
		names = append(names, subject.DisplayName)
	}
	switch len(names) {
	case 0:
		return "they"
	case 1:
		return names[0]
	case 2:
		return names[0] + " & " + names[1]
	default:
		return strings.Join(names[:len(names)-1], ", ") + " & " + names[len(names)-1]
	}
}

func (s *Service) championDisplay(ctx context.Context, marketID string) (thumbnail, playing, lineup string, err error) {
	if s.Champions == nil {
		return "", "", "", nil
	}
	subjects, err := s.Store.RiotMarketSubjects(ctx, marketID)
	if err != nil {
		return "", "", "", err
	}
	if len(subjects) == 0 {
		return "", "", "", nil
	}
	lines := make([]string, 0, len(subjects))
	for _, subject := range subjects {
		champion := s.championCell(ctx, subject.ChampionID)
		if champion == "" {
			champion = "Champion unavailable"
		}
		lines = append(lines, champion+" "+subject.DisplayName)
	}
	thumbnail = s.Champions.IconURL(ctx, subjects[0].ChampionID)
	playing = strings.Join(lines, "\n")
	participants, err := s.Store.RiotMarketParticipants(ctx, marketID)
	if err != nil {
		return thumbnail, playing, "", err
	}
	lineup = s.teamLineup(ctx, subjects[0].TeamID, participants)
	return thumbnail, playing, lineup, nil
}

func (s *Service) teamLineup(ctx context.Context, ourTeam int, participants []domain.RiotParticipant) string {
	var allyParticipants, enemyParticipants []domain.RiotParticipant
	for _, participant := range participants {
		if participant.TeamID == ourTeam {
			allyParticipants = append(allyParticipants, participant)
		} else {
			enemyParticipants = append(enemyParticipants, participant)
		}
	}
	allies := s.teamCells(ctx, allyParticipants)
	enemies := s.teamCells(ctx, enemyParticipants)
	if len(allies) == 0 && len(enemies) == 0 {
		return ""
	}
	header := s.roleHeader(ctx)
	lines := []string{"⬛ " + header}
	if len(allies) > 0 {
		lines = append(lines, "🟦 "+strings.Join(allies, "  "))
	}
	if len(enemies) > 0 {
		lines = append(lines, "🟥 "+strings.Join(enemies, "  "))
	}
	return strings.Join(lines, "\n")
}

func (s *Service) teamCells(ctx context.Context, participants []domain.RiotParticipant) []string {
	ordered := s.orderTeamByRole(ctx, participants)
	cells := make([]string, 0, len(ordered))
	for _, participant := range ordered {
		if name := s.championCell(ctx, participant.ChampionID); name != "" {
			cells = append(cells, name)
		}
	}
	return cells
}

const (
	laneTop = iota
	laneJungle
	laneMid
	laneBot
	laneSupport
)

// orderTeamByRole puts a five-player team in Top/Jungle/Mid/Bot/Support order.
// A settled game uses the positions Riot recorded. A live one has none, since
// Spectator-v5 does not expose them, so it takes the most probable one-to-one
// assignment instead.
func (s *Service) orderTeamByRole(ctx context.Context, team []domain.RiotParticipant) []domain.RiotParticipant {
	if len(team) != 5 {
		return team
	}
	if ordered, ok := byRecordedPosition(team); ok {
		return ordered
	}
	if s.Champions == nil {
		return team
	}
	bestScore := math.Inf(-1)
	best := append([]domain.RiotParticipant(nil), team...)
	used := make([]bool, len(team))
	chosen := make([]domain.RiotParticipant, len(team))
	var assign func(role int, score float64)
	assign = func(role int, score float64) {
		if role == len(chosen) {
			if score > bestScore {
				bestScore = score
				copy(best, chosen)
			}
			return
		}
		for i, participant := range team {
			if used[i] {
				continue
			}
			used[i] = true
			chosen[role] = participant
			assign(role+1, score+s.roleScore(ctx, participant, role))
			used[i] = false
		}
	}
	assign(0, 0)
	return best
}

// byRecordedPosition orders a team by the positions Riot recorded, when every
// player has a distinct one.
func byRecordedPosition(team []domain.RiotParticipant) ([]domain.RiotParticipant, bool) {
	ordered := make([]domain.RiotParticipant, len(domain.Positions))
	filled := 0
	for _, participant := range team {
		lane := slices.Index(domain.Positions[:], participant.Position)
		if lane < 0 || ordered[lane].ChampionID != 0 {
			return nil, false
		}
		ordered[lane] = participant
		filled++
	}
	return ordered, filled == len(ordered)
}

// roleScore is the log-probability that a participant plays a role, so the
// highest total is the most probable lineup rather than a sum of hunches.
func (s *Service) roleScore(ctx context.Context, participant domain.RiotParticipant, role int) float64 {
	if participant.Spell1ID == 11 || participant.Spell2ID == 11 { // Smite
		if role == laneJungle {
			return 0
		}
		return -50
	}
	weights, ok := s.Champions.PositionRates(ctx, participant.ChampionID)
	if !ok {
		weights = tagWeights(s.Champions.Tags(ctx, participant.ChampionID))
	}
	var total float64
	for _, w := range weights {
		total += w
	}
	if total <= 0 {
		return 0
	}
	// An off-meta pick is unlikely, not impossible: floor it so one odd
	// champion cannot drag the whole team into a worse lineup.
	return math.Log(max(weights[role]/total, 0.01))
}

// tagWeights is the fallback for a champion the play-rate data does not know
// yet, such as one released since it was last updated.
func tagWeights(tags []string) [5]float64 {
	weights := [5]float64{1, 1, 1, 1, 1}
	for _, tag := range tags {
		var add [5]float64
		switch tag {
		case "Fighter":
			add = [5]float64{7, 5, 2, 1, 1}
		case "Tank":
			add = [5]float64{6, 4, 1, 0, 5}
		case "Mage":
			add = [5]float64{1, 1, 7, 2, 3}
		case "Assassin":
			add = [5]float64{3, 5, 7, 0, 0}
		case "Marksman":
			add = [5]float64{2, 1, 1, 8, 2}
		case "Support":
			add = [5]float64{1, 1, 2, 2, 8}
		}
		for i := range weights {
			weights[i] += add[i]
		}
	}
	return weights
}

func (s *Service) championCell(ctx context.Context, championID int) string {
	if mention := s.ChampionEmojis.Mention(ctx, championID); mention != "" {
		return mention
	}
	return s.Champions.DisplayName(ctx, championID)
}

func (s *Service) roleHeader(ctx context.Context) string {
	mentions := s.RoleEmojis.Mentions(ctx)
	fallbacks := []string{"TOP", "JG", "MID", "BOT", "SUP"}
	for i, mention := range mentions {
		if mention == "" {
			mentions[i] = fallbacks[i]
		}
	}
	return strings.Join(mentions, "  ")
}
