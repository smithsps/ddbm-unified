package app

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/smithsps/ddbm-unified/internal/discord"
	"github.com/smithsps/ddbm-unified/internal/domain"
	"github.com/smithsps/ddbm-unified/internal/ports"
)

func (s *Service) showSlip(ctx context.Context, in ports.Interaction, marketID, side, notice string) error {
	if side != domain.SideWin && side != domain.SideLose {
		return s.reply(ctx, in, "Pick a market and a side.")
	}
	if err := s.ensureWelcome(ctx, in.User.ID); err != nil {
		return err
	}
	m, err := s.Store.GetMarket(ctx, s.GuildID, marketID)
	if err != nil {
		return err
	}
	p, err := s.Store.GetMarketProjection(ctx, marketID)
	if err != nil {
		return err
	}
	balance, err := s.Store.Balance(ctx, s.GuildID, in.User.ID)
	if err != nil {
		return err
	}
	bettors, err := s.Store.MarketBettors(ctx, marketID)
	if err != nil {
		return err
	}
	win, lose, _, err := s.Store.MarketTotals(ctx, marketID)
	if err != nil {
		return err
	}
	slip := discord.BetSlip{Identity: discord.MarketIdentity{MarketID: marketID, Nonce: p.Nonce}, MarketTitle: m.Title, Side: side, SideLabel: sideLabel(m, side), Balance: balance, Notice: notice}
	for _, b := range bettors {
		if b.UserID != in.User.ID {
			continue
		}
		if b.Side != side {
			slip.Blocked = true
			slip.Notice = otherSideText(m, b)
		} else {
			slip.Stake = b.Stake
		}
	}
	slip.MaxBet = domain.MaxBet(balance, slip.Stake)
	blocked, err := s.subjectCannotLose(ctx, m, in.User.ID, side)
	if err != nil {
		return err
	}
	if blocked {
		slip.Blocked = true
		slip.Notice = "You can't bet Loss on your own game."
	}
	if m.State != domain.MarketOpen || (!m.LocksAt.IsZero() && !s.now().Before(m.LocksAt)) {
		slip.Blocked = true
		slip.Notice = closedBetText(m)
	}
	if side == domain.SideWin {
		slip.PaysAbout = domain.EstimatedProfit(slip.Stake, win, lose)
	} else {
		slip.PaysAbout = domain.EstimatedProfit(slip.Stake, lose, win)
	}
	return s.Discord.EditOriginalResponse(ctx, in, discord.RenderBetSlip(slip))
}

func (s *Service) quickBet(ctx context.Context, in ports.Interaction, action discord.MarketAction) error {
	side, raw, ok := strings.Cut(action.Value, ":")
	if !ok || (side != domain.SideWin && side != domain.SideLose) {
		return s.reply(ctx, in, "Pick a market and a side.")
	}
	original, replayed, err := s.Store.BetRequestAmount(ctx, "bet:"+in.ID)
	if err != nil {
		return err
	}
	if replayed {
		return s.betAndShowSlip(ctx, in, action.Identity.MarketID, side, original)
	}
	var amount int64
	if raw == "max" {
		if err := s.ensureWelcome(ctx, in.User.ID); err != nil {
			return err
		}
		if amount, err = s.maxBet(ctx, in.User.ID, action.Identity.MarketID); err != nil {
			return err
		}
		if amount <= 0 {
			return s.showSlip(ctx, in, action.Identity.MarketID, side, fmt.Sprintf("You're already at the %d max.", domain.MatchCap))
		}
	} else {
		amount, err = strconv.ParseInt(raw, 10, 64)
		if amount != 25 && amount != 50 && amount != 100 {
			return s.reply(ctx, in, "Pick a preset amount.")
		}
	}
	if err != nil {
		return err
	}
	return s.betAndShowSlip(ctx, in, action.Identity.MarketID, side, amount)
}

func (s *Service) maxBet(ctx context.Context, user, marketID string) (int64, error) {
	balance, err := s.Store.Balance(ctx, s.GuildID, user)
	if err != nil {
		return 0, err
	}
	bettors, err := s.Store.MarketBettors(ctx, marketID)
	if err != nil {
		return 0, err
	}
	var stake int64
	for _, b := range bettors {
		if b.UserID == user {
			stake = b.Stake
		}
	}
	return domain.MaxBet(balance, stake), nil
}

func (s *Service) betAndShowSlip(ctx context.Context, in ports.Interaction, marketID, side string, amount int64) error {
	bet, notice, err := s.tryBet(ctx, in.User.ID, marketID, side, amount, "bet:"+in.ID)
	if err != nil {
		return s.fail(ctx, in, "place your bet", err)
	}
	if notice == "" {
		m, err := s.Store.GetMarket(ctx, s.GuildID, marketID)
		if err != nil {
			return err
		}
		more := ""
		if bet.Stake > amount {
			more = " more"
		}
		notice = fmt.Sprintf("✅ %d%s on %s", amount, more, sideLabel(m, side))
	}
	return s.showSlip(ctx, in, marketID, side, notice)
}

func (s *Service) claimDailyFromSlip(ctx context.Context, in ports.Interaction, action discord.MarketAction) error {
	if action.Value != domain.SideWin && action.Value != domain.SideLose {
		return s.reply(ctx, in, "Pick a market and a side.")
	}
	if err := s.ensureWelcome(ctx, in.User.ID); err != nil {
		return err
	}
	_, claimed, err := s.Store.ClaimGrant(ctx, domain.GrantRequest{GuildID: s.GuildID, UserID: in.User.ID, Kind: domain.GrantDaily, RequestKey: "daily:" + in.ID, Now: s.now()})
	if err != nil {
		return err
	}
	notice := fmt.Sprintf("🎁 +%d coins", domain.Daily50Amount)
	if !claimed {
		notice = fmt.Sprintf("Already claimed today. Next claim <t:%d:R>.", s.alertExpiry(s.now()).Unix())
	}
	return s.showSlip(ctx, in, action.Identity.MarketID, action.Value, notice)
}
