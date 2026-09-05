package sqlite

import (
	"context"
	"testing"

	"github.com/smithsps/ddbm-unified/internal/domain"
)

func TestRiotMarketChampionSubjectsAndParticipantsRoundTrip(t *testing.T) {
	s := newStore(t)
	market := domain.Market{ID: "lol-match-1", GuildID: guild, Title: "League", CreatedBy: "system", SubjectID: "u1", WinLabel: "Win", LoseLabel: "Loss", LocksAt: at(13)}
	subjects := []domain.RiotSubject{{PUUID: "p1", DiscordUserID: "u1", DisplayName: "Player", PlatformID: "NA1", TeamID: 100, ChampionID: 62}}
	participants := []domain.RiotParticipant{{ChampionID: 62, TeamID: 100}, {ChampionID: 1, TeamID: 100}, {ChampionID: 2, TeamID: 200}}
	err := s.CreateRiotMarket(context.Background(), domain.CreateMarketRequest{Market: market, ActorID: "system", RequestKey: "riot-open-1", Now: at(12)}, domain.RiotMarket{GameID: "game-1", MatchID: "match-1", RegionalRoute: "americas", SubjectPUUID: "p1"}, subjects, participants)
	if err != nil {
		t.Fatal(err)
	}
	gotSubjects, err := s.RiotMarketSubjects(context.Background(), market.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(gotSubjects) != 1 || gotSubjects[0].ChampionID != 62 {
		t.Fatalf("subjects = %#v", gotSubjects)
	}
	gotParticipants, err := s.RiotMarketParticipants(context.Background(), market.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(gotParticipants) != 3 || gotParticipants[2] != participants[2] {
		t.Fatalf("participants = %#v", gotParticipants)
	}
}
