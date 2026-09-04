package app

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/smithsps/ddbm-unified/internal/domain"
	"github.com/smithsps/ddbm-unified/internal/ports"
)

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
	if errors.Is(err, domain.ErrConflict) {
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
