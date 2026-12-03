package domain

import (
	"errors"
	"time"
)

type MarketState string

const (
	MarketOpen                MarketState = "open"
	MarketLocked              MarketState = "locked"
	MarketPendingConfirmation MarketState = "pending_confirmation"
	MarketResolved            MarketState = "resolved"
	MarketCanceled            MarketState = "canceled"
)

type Market struct {
	ID, GuildID, Title, CreatedBy               string
	SubjectID                                   string
	WinLabel, LoseLabel                         string
	State                                       MarketState
	WinningSide                                 string
	Revision                                    int
	CreatedAt, LocksAt, ResolvedAt, ConfirmedAt time.Time
}

// MarketSummary is the admin listing projection.
type MarketSummary struct {
	ID, Title, State string
	UpdatedAt        time.Time
}

func (m Market) Valid() error {
	if m.ID == "" || m.GuildID == "" || m.Title == "" || m.CreatedBy == "" || m.WinLabel == "" || m.LoseLabel == "" || m.WinLabel == m.LoseLabel {
		return errors.New("market requires id, guild, creator, title, and distinct win/lose labels")
	}
	return nil
}

const (
	SideWin  = "win"
	SideLose = "lose"
)

func (m Market) HasSide(side string) bool { return side == SideWin || side == SideLose }

type Bet struct {
	ID                     int64
	MarketID, UserID, Side string
	Stake                  int64
	CreatedAt              time.Time
}

// MarketBettor is the display data for one current stake on a market board.
type MarketBettor struct {
	UserID, DisplayName, Side string
	Stake                     int64
}

// MarketPayout is one successful settlement shown on a resolved market board.
type MarketPayout struct {
	UserID, DisplayName string
	Payout              int64
}
type CreateMarketRequest struct {
	Market              Market
	ActorID, RequestKey string
	Now                 time.Time
}
type PlaceBetRequest struct {
	GuildID, MarketID, UserID, Side, RequestKey string
	Amount                                      int64
	Now                                         time.Time
}
type LockMarketRequest struct {
	GuildID, MarketID, ActorID, RequestKey string
	Now                                    time.Time
}
type ResolveMarketRequest struct {
	GuildID, MarketID, ActorID, WinningSide, RequestKey string
	Now                                                 time.Time
}

// ConfirmMarketRequest is authorized by the application. The store additionally
// enforces that the confirmer is not the resolver.
type ConfirmMarketRequest struct {
	GuildID, MarketID, ActorID, RequestKey string
	Now                                    time.Time
}
type CancelMarketRequest struct {
	// NextGameState makes expiration and shared-game refunds conditional on still waiting.
	NextGameState                          string
	GuildID, MarketID, ActorID, RequestKey string
	Now                                    time.Time
}
type Settlement struct {
	MarketID, UserID string
	Stake, Payout    int64
	Won              bool
}

// MatchCap is the most of a winning stake the house matches when the losing
// pool is too thin to pay it.
const MatchCap int64 = 1000

// MaxBet tops a stake up to the match cap: coins past it earn no extra match.
func MaxBet(balance, stake int64) int64 {
	return max(min(balance, MatchCap-stake), 0)
}

// LegacyProfit returns profit, rather than the winner's total credit.
func LegacyProfit(stake, winningPool, losingPool int64) (profit, cappedShare int64) {
	if stake <= 0 || winningPool <= 0 {
		return 0, 0
	}
	raw := stake * losingPool / winningPool
	cappedShare = raw
	if max := stake * 5; cappedShare > max {
		cappedShare = max
	}
	profit = cappedShare
	floor := stake
	if floor > MatchCap {
		floor = MatchCap
	}
	if profit < floor {
		profit = floor
	}
	return profit, cappedShare
}

type LegacySettlementAudit struct{ LosingPool, CappedProfit, Profit, PotSurplus, Topup, PoolDraw, Minted, PoolDelta int64 }

func LegacyAudit(losingPool, preexistingPool int64, stakes []int64, winningPool int64) LegacySettlementAudit {
	a := LegacySettlementAudit{LosingPool: losingPool}
	for _, s := range stakes {
		p, c := LegacyProfit(s, winningPool, losingPool)
		a.Profit += p
		a.CappedProfit += c
	}
	a.PotSurplus = losingPool - a.CappedProfit
	a.Topup = a.Profit - a.CappedProfit
	if a.Topup > preexistingPool {
		a.PoolDraw = preexistingPool
	} else {
		a.PoolDraw = a.Topup
	}
	a.Minted = a.Topup - a.PoolDraw
	a.PoolDelta = a.PotSurplus - a.PoolDraw
	return a
}

// EstimatedProfit uses the settlement rule with the current pools.
func EstimatedProfit(stake, sidePool, otherPool int64) int64 {
	profit, _ := LegacyProfit(stake, sidePool, otherPool)
	return profit
}
