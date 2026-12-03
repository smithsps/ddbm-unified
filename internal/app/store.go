// Package app is the application layer: it turns Discord interactions and
// admin requests into store operations, and keeps the persistent Discord
// market boards in step with stored market state. It owns no SQL and no
// discordgo types.
package app

import (
	"context"
	"time"

	"github.com/smithsps/ddbm-unified/internal/domain"
)

// Store is everything the application needs from durable storage. The sqlite
// store satisfies it; keeping it an interface here documents the dependency
// and keeps the direction of the import honest.
type Store interface {
	CreateNextGameMarket(context.Context, domain.CreateMarketRequest, domain.NextGameMarket) (string, bool, error)
	GetNextGameMarket(context.Context, string) (domain.NextGameMarket, error)
	WaitingNextGameMarkets(context.Context, string, []string) ([]domain.NextGameMarket, error)
	ExpiredNextGameMarkets(context.Context, string, time.Time) ([]domain.NextGameMarket, error)
	SetNextGameState(context.Context, string, string, time.Time) error
	BindNextGameMarket(context.Context, string, string, time.Time, domain.RiotMarket, []domain.RiotSubject, []domain.RiotParticipant, string, string, time.Time) error

	FoldableMarkets(context.Context, string, int) ([]string, error)
	AppendRollupEntry(context.Context, domain.RollupEntry, int, string, time.Time) (int, error)
	PendingRollups(context.Context, string, time.Time, int) ([]domain.RollupProjection, error)
	RollupEntries(context.Context, string, string, int) ([]domain.RollupEntry, error)
	UpdateRollupProjection(context.Context, domain.RollupProjection, time.Time) error
	ResetRollupProjection(context.Context, string, string, int, time.Time) error
	RollupEntriesAwaitingRemoval(context.Context, string) ([]string, error)
	MarkBoardRemoved(context.Context, string) error
	RecordMarketPing(context.Context, string, string, string, time.Time) error
	MarketPings(context.Context, string) ([]domain.MarketPing, error)
	DeleteMarketPings(context.Context, string) error

	SetVoiceCategory(ctx context.Context, guildID, categoryID string, at time.Time) error
	ClearVoiceCategory(ctx context.Context, guildID string) error
	VoiceSettings(ctx context.Context, guildID string) (domain.VoiceSettings, error)
	SetVoiceHub(ctx context.Context, guildID, hubChannelID string, at time.Time) error
	SetVoiceChampionNames(ctx context.Context, guildID string, enabled bool, at time.Time) error
	CreateVoiceRoom(ctx context.Context, r domain.VoiceRoom, at time.Time) error
	VoiceRoomByOwner(ctx context.Context, guildID, ownerID string) (domain.VoiceRoom, error)
	ListVoiceRooms(ctx context.Context, guildID string) ([]domain.VoiceRoom, error)
	SetVoiceRoomEmptySweeps(ctx context.Context, channelID string, n int) error
	DeleteVoiceRoom(ctx context.Context, channelID string) error

	Balance(ctx context.Context, guildID, userID string) (int64, error)
	Credit(context.Context, domain.CreditRequest) (domain.LedgerEntry, error)
	ClaimGrant(context.Context, domain.GrantRequest) (domain.LedgerEntry, bool, error)

	ClaimVanity(context.Context, domain.VanityClaimRequest) error
	VanityTotals(ctx context.Context, guildID, userID string, kind domain.VanityType, at time.Time) (daily, weekly int, err error)
	VanityReceived(ctx context.Context, guildID, userID string) (map[domain.VanityType]int, error)
	VanityGivenTo(ctx context.Context, guildID, giverID, recipientID string, kind domain.VanityType) (int, error)
	VanityTopRecipients(ctx context.Context, guildID string, kind domain.VanityType, limit int) ([]domain.VanityLeaderboardEntry, error)

	CreateMarket(context.Context, domain.CreateMarketRequest) error
	GetMarket(ctx context.Context, guildID, id string) (domain.Market, error)
	MarketTotals(ctx context.Context, marketID string) (win, lose int64, bettors int, err error)
	MarketBettors(ctx context.Context, marketID string) ([]domain.MarketBettor, error)
	MarketPayouts(ctx context.Context, marketID string) ([]domain.MarketPayout, error)
	MarketSummaries(ctx context.Context, guildID string, limit int) ([]domain.MarketSummary, error)
	MarketCreator(ctx context.Context, guildID, marketID string) (string, error)
	BetExists(ctx context.Context, marketID, userID string) (bool, error)
	BetRequestAmount(context.Context, string) (int64, bool, error)
	PlaceBet(context.Context, domain.PlaceBetRequest) (domain.Bet, error)
	LockMarket(context.Context, domain.LockMarketRequest) error
	LockDueMarkets(ctx context.Context, guildID string, at time.Time) (int, error)
	ResolveMarket(context.Context, domain.ResolveMarketRequest) error
	ConfirmMarket(context.Context, domain.ConfirmMarketRequest) ([]domain.Settlement, error)
	CancelMarket(context.Context, domain.CancelMarketRequest) error

	ClaimMarketProjection(ctx context.Context, p domain.MarketProjection, at time.Time) error
	GetMarketProjection(ctx context.Context, marketID string) (domain.MarketProjection, error)
	UpdateMarketProjection(ctx context.Context, p domain.MarketProjection, at time.Time) error
	PendingProjections(ctx context.Context, guildID string, at time.Time, limit int) ([]domain.MarketProjection, error)
	TouchProjection(ctx context.Context, marketID string, at time.Time) error
	ResetProjection(ctx context.Context, marketID string, at time.Time) error

	// ResetHour is the UTC hour the economy day turns over, as configured on
	// the store that windows every claim.
	ResetHour() int

	// League auto-betting.
	ListRiotAccounts(ctx context.Context, guildID string) ([]domain.RiotAccount, error)
	DueRiotAccounts(ctx context.Context, guildID string, at time.Time, limit int) ([]domain.RiotAccount, error)
	UpsertRiotAccount(ctx context.Context, a domain.RiotAccount, at time.Time) error
	SetRiotAutoWatch(ctx context.Context, guildID, puuid string, watch bool, at time.Time) error
	DeleteRiotAccount(ctx context.Context, guildID, puuid string) error
	RecordRiotPoll(ctx context.Context, guildID, puuid, status, failure string, at, next time.Time) error
	DeferRiotAccount(ctx context.Context, guildID, puuid string, until time.Time) error
	CreateRiotMarket(ctx context.Context, r domain.CreateMarketRequest, riot domain.RiotMarket, subjects []domain.RiotSubject, participants []domain.RiotParticipant) error
	DueRiotMarkets(ctx context.Context, state string, at time.Time, limit int) ([]domain.RiotMarket, error)
	GetRiotMarket(ctx context.Context, marketID string) (domain.RiotMarket, error)
	RiotMarketSubjects(ctx context.Context, marketID string) ([]domain.RiotSubject, error)
	RiotMarketParticipants(ctx context.Context, marketID string) ([]domain.RiotParticipant, error)
	ScheduleRiotPoll(ctx context.Context, marketID string, next time.Time, failure string) error
	RecordTrackingPoll(ctx context.Context, marketID string, misses int, next time.Time) error
	AdvanceRiotMarket(ctx context.Context, marketID, state string, at, next time.Time) error
	RecordRiotMatch(ctx context.Context, marketID string, ended time.Time, players []domain.RiotParticipant) error

	// Role menus.
	CreateRoleMenu(ctx context.Context, m domain.RoleMenu, at time.Time) error
	UpdateRoleMenu(ctx context.Context, guildID, id, title, description string, at time.Time) error
	DeleteRoleMenu(ctx context.Context, guildID, id string) error
	AddRoleMenuOption(ctx context.Context, guildID string, o domain.RoleMenuOption, at time.Time) error
	DeleteRoleMenuOption(ctx context.Context, guildID, menuID string, optionID int64, at time.Time) error
	GetRoleMenu(ctx context.Context, id string) (domain.RoleMenu, error)
	ListRoleMenus(ctx context.Context, guildID string) ([]domain.RoleMenu, error)
	PendingRoleMenus(ctx context.Context, guildID string, at time.Time, limit int) ([]domain.RoleMenu, error)
	UpdateRoleMenuProjection(ctx context.Context, m domain.RoleMenu, at time.Time) error
	ResetRoleMenuProjection(ctx context.Context, id string, at time.Time) error

	// Betting alert subscriptions and the betting records.
	EnableBettingAlert(ctx context.Context, guildID, userID string, expiresAt, at time.Time) error
	DisableBettingAlert(ctx context.Context, guildID, userID string) (bool, error)
	MarkAlertRoleApplied(ctx context.Context, guildID, userID string, applied bool, at time.Time) error
	ActiveAlerts(ctx context.Context, guildID string, at time.Time) ([]domain.BettingAlert, error)
	ExpiredAlerts(ctx context.Context, guildID string, at time.Time) ([]domain.BettingAlert, error)
	RecordPicks(ctx context.Context, guildID string) ([]domain.RecordPick, error)
	ListRecordHolders(ctx context.Context, guildID string) ([]domain.RecordHolder, error)
	UpsertRecordHolder(ctx context.Context, h domain.RecordHolder, at time.Time) error
	DeactivateRecordHolder(ctx context.Context, guildID, record string, at time.Time) error
	MarkRecordRole(ctx context.Context, guildID, record, userID string, at time.Time) error

	UpsertGuildMember(context.Context, domain.GuildMember) error
	DisplayName(ctx context.Context, guildID, userID string) (string, error)
	CheckSchema(context.Context) error
}
