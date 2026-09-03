package ports

import (
	"context"
	"github.com/smithsps/ddbm-unified/internal/domain"
)

// Store is the durable application boundary. IDs are Discord snowflakes and
// therefore strings, never integer database identifiers.
type Store interface {
	Balance(context.Context, string, string) (int64, error)
	Credit(context.Context, domain.CreditRequest) (domain.LedgerEntry, error)
	ClaimGrant(context.Context, domain.GrantRequest) (domain.LedgerEntry, bool, error)
	ClaimVanity(context.Context, domain.VanityClaimRequest) error
	CreateMarket(context.Context, domain.CreateMarketRequest) error
	GetMarket(context.Context, string, string) (domain.Market, error)
	PlaceBet(context.Context, domain.PlaceBetRequest) (domain.Bet, error)
	LockMarket(context.Context, domain.LockMarketRequest) error
	ResolveMarket(context.Context, domain.ResolveMarketRequest) error
	ConfirmMarket(context.Context, domain.ConfirmMarketRequest) ([]domain.Settlement, error)
	CancelMarket(context.Context, domain.CancelMarketRequest) error
}
