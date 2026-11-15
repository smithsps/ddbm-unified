package app

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/smithsps/ddbm-unified/internal/discord"
	"github.com/smithsps/ddbm-unified/internal/domain"
	"github.com/smithsps/ddbm-unified/internal/ports"
)

const nextGameTTL = 12 * time.Hour

func (s *Service) openNextGame(ctx context.Context, in ports.Interaction, action discord.MarketAction) error {
	subjects, err := s.Store.RiotMarketSubjects(ctx, action.Identity.MarketID)
	if err != nil {
		return err
	}
	var subject domain.RiotSubject
	for _, candidate := range subjects {
		if candidate.DiscordUserID == action.Value {
			subject = candidate
			break
		}
	}
	if subject.DiscordUserID == "" {
		return s.reply(ctx, in, "That player is not a subject of this game.")
	}
	now := s.now()
	name := subject.DisplayName
	if name == "" {
		name = subject.DiscordUserID
	}
	m := domain.Market{ID: "next-" + in.ID, GuildID: s.GuildID, Title: name + "'s next game", WinLabel: "Win", LoseLabel: "Loss", SubjectID: subject.DiscordUserID, CreatedBy: in.User.ID}
	id, created, err := s.Store.CreateNextGameMarket(ctx, domain.CreateMarketRequest{Market: m, ActorID: in.User.ID, RequestKey: "nextgame:" + in.ID, Now: now}, domain.NextGameMarket{MarketID: m.ID, GuildID: s.GuildID, SubjectUserID: subject.DiscordUserID, SubjectPUUID: subject.PUUID, SubjectName: name, ExpiresAt: now.Add(nextGameTTL), CreatedAt: now})
	if err != nil {
		return s.fail(ctx, in, "open the next-game market", err)
	}
	if created {
		if err := s.registerBoard(ctx, id, now); err != nil {
			return err
		}
		if err := s.ProjectMarket(ctx, id); err != nil {
			s.log("next-game board pending: %v", err)
		}
		s.announceMarket(ctx, id, "new market: **"+m.Title+"**")
		return s.reply(ctx, in, "Opened **%s**. Its board is at the bottom of <#%s>.", m.Title, s.MarketChannelID)
	}
	existing, err := s.Store.GetMarket(ctx, s.GuildID, id)
	if err != nil {
		return err
	}
	p, err := s.Store.GetMarketProjection(ctx, id)
	if errors.Is(err, domain.ErrNotFound) {
		if err = s.registerBoard(ctx, id, now); err != nil {
			return err
		}
		p, err = s.Store.GetMarketProjection(ctx, id)
	}
	if err != nil {
		return err
	}
	link := fmt.Sprintf("<#%s>", p.ChannelID)
	if p.MessageID != "" {
		link = fmt.Sprintf("https://discord.com/channels/%s/%s/%s", s.GuildID, p.ChannelID, p.MessageID)
	}
	return s.reply(ctx, in, "**%s** is already open: %s", existing.Title, link)
}
func (s *Service) expireNextGames(ctx context.Context) error {
	waiting, err := s.Store.ExpiredNextGameMarkets(ctx, s.GuildID, s.now())
	if err != nil {
		return err
	}
	var failures error
	for _, n := range waiting {
		err := s.Store.CancelMarket(ctx, domain.CancelMarketRequest{GuildID: s.GuildID, MarketID: n.MarketID, ActorID: systemActor, RequestKey: "nextgame:expire:" + n.MarketID, Now: s.now(), NextGameState: domain.NextGameExpired})
		if errors.Is(err, domain.ErrConflict) {
			current, readErr := s.Store.GetNextGameMarket(ctx, n.MarketID)
			if readErr == nil && current.State != domain.NextGameWaiting {
				continue
			}
			err = errors.Join(err, readErr)
		}
		failures = errors.Join(failures, err)
	}
	return failures
}
