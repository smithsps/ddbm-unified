package domain

import (
	"errors"
	"time"
)

const (
	Grant500Amount int64 = 500
	Daily50Amount  int64 = 50
)

type EntryKind string

const (
	EntryGrant      EntryKind = "grant"
	EntryDaily      EntryKind = "daily"
	EntryBetEscrow  EntryKind = "bet_escrow"
	EntryBetPayout  EntryKind = "bet_payout"
	EntryBetRefund  EntryKind = "bet_refund"
	EntryAdjustment EntryKind = "adjustment"
)

type LedgerEntry struct {
	GuildID        string
	ID             int64
	UserID         string
	Amount         int64 // signed. Debits are negative.
	Kind           EntryKind
	Reference      string
	IdempotencyKey string
	CreatedAt      time.Time
}

type CreditRequest struct {
	GuildID, UserID       string
	Amount                int64
	Kind                  EntryKind
	Reference, RequestKey string
	Now                   time.Time
}

type GrantKind string

const (
	GrantWelcome GrantKind = "grant500"
	GrantDaily   GrantKind = "daily50"
)

func (g GrantKind) Amount() (int64, error) {
	switch g {
	case GrantWelcome:
		return Grant500Amount, nil
	case GrantDaily:
		return Daily50Amount, nil
	}
	return 0, errors.New("unknown grant kind")
}

type GrantRequest struct {
	GuildID, UserID, RequestKey string
	Kind                        GrantKind
	Now                         time.Time
}
