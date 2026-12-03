package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/smithsps/ddbm-unified/internal/domain"
	"github.com/smithsps/ddbm-unified/internal/ports"
	"github.com/smithsps/ddbm-unified/internal/riot"
)

type fakeChampionData struct {
	names, slugs map[int]string
	tags         map[int][]string
	icons        map[int][]byte
	rates        map[int][5]float64
}

func (f fakeChampionData) PositionRates(_ context.Context, id int) ([5]float64, bool) {
	r, ok := f.rates[id]
	return r, ok
}

func (f fakeChampionData) DisplayName(_ context.Context, id int) string { return f.names[id] }
func (f fakeChampionData) Tags(_ context.Context, id int) []string {
	return append([]string(nil), f.tags[id]...)
}
func (f fakeChampionData) IconURL(_ context.Context, id int) string {
	if f.slugs[id] == "" {
		return ""
	}
	return "https://icons.test/" + f.slugs[id] + ".png"
}
func (f fakeChampionData) Slug(_ context.Context, id int) string { return f.slugs[id] }
func (f fakeChampionData) IconBytes(_ context.Context, id int) ([]byte, error) {
	if icon, ok := f.icons[id]; ok {
		return icon, nil
	}
	return nil, errors.New("unknown icon")
}

var _ riot.ChampionData = fakeChampionData{}

func TestChampionDisplayBuildsTrackedAndFullRosterViews(t *testing.T) {
	svc, _, store, _ := newService(t)
	champions := fakeChampionData{names: map[int]string{62: "Wukong", 1: "Annie", 2: "Olaf"}, slugs: map[int]string{62: "MonkeyKing", 1: "Annie", 2: "Olaf"}, icons: map[int][]byte{62: {1}}}
	svc.Champions = champions
	market := domain.Market{ID: "lol-champs", GuildID: testGuild, Title: "League", CreatedBy: "system", SubjectID: "u1", WinLabel: "Win", LoseLabel: "Loss", LocksAt: time.Now()}
	err := store.CreateRiotMarket(context.Background(), domain.CreateMarketRequest{Market: market, ActorID: "system", RequestKey: "champs", Now: time.Now()}, domain.RiotMarket{GameID: "game-champs", MatchID: "match-champs", RegionalRoute: "americas", SubjectPUUID: "p1"}, []domain.RiotSubject{{PUUID: "p1", DiscordUserID: "u1", DisplayName: "Player", PlatformID: "NA1", TeamID: 100, ChampionID: 62}}, []domain.RiotParticipant{{ChampionID: 62, TeamID: 100}, {ChampionID: 1, TeamID: 200}})
	if err != nil {
		t.Fatal(err)
	}
	thumbnail, playing, lineup, err := svc.championDisplay(context.Background(), market.ID)
	if err != nil || thumbnail == "" || playing != "Wukong Player" || lineup != "⬛ TOP  JG  MID  BOT  SUP\n🟦 Wukong\n🟥 Annie" {
		t.Fatalf("display = %q %q %q, %v", thumbnail, playing, lineup, err)
	}
	if err := store.CreateRiotMarket(context.Background(), domain.CreateMarketRequest{Market: domain.Market{ID: "lol-many", GuildID: testGuild, Title: "League", CreatedBy: "system", SubjectID: "u1", WinLabel: "Win", LoseLabel: "Loss", LocksAt: time.Now()}, ActorID: "system", RequestKey: "many", Now: time.Now()}, domain.RiotMarket{GameID: "game-many", MatchID: "match-many", RegionalRoute: "americas", SubjectPUUID: "p1"}, []domain.RiotSubject{{PUUID: "p1", DisplayName: "A", TeamID: 100, ChampionID: 62}, {PUUID: "p2", DisplayName: "B", TeamID: 100, ChampionID: 2}}, nil); err != nil {
		t.Fatal(err)
	}
	thumbnail, playing, _, err = svc.championDisplay(context.Background(), "lol-many")
	if err != nil || thumbnail != "https://icons.test/MonkeyKing.png" || playing != "Wukong A\nOlaf B" {
		t.Fatalf("multiple display = %q %q, %v", thumbnail, playing, err)
	}
	thumbnail, playing, lineup, err = svc.championDisplay(context.Background(), "plain-prop")
	if err != nil || thumbnail != "" || playing != "" || lineup != "" {
		t.Fatalf("prop display = %q %q %q, err %v", thumbnail, playing, lineup, err)
	}
	svc.Champions = nil
	svc.Store = nil
	if thumbnail, playing, lineup, err := svc.championDisplay(context.Background(), "anything"); thumbnail != "" || playing != "" || lineup != "" || err != nil {
		t.Fatalf("nil client = %q %q %q %v", thumbnail, playing, lineup, err)
	}
}

func TestTeamLineupSplitsTeamsAndSkipsUnknownChampions(t *testing.T) {
	svc := &Service{Champions: fakeChampionData{names: map[int]string{1: "Annie", 2: "Olaf"}}}
	if got := svc.teamLineup(context.Background(), 100, []domain.RiotParticipant{{ChampionID: 1, TeamID: 100}, {ChampionID: 2, TeamID: 200}, {ChampionID: 99, TeamID: 200}}); got != "⬛ TOP  JG  MID  BOT  SUP\n🟦 Annie\n🟥 Olaf" {
		t.Fatalf("lineup = %q", got)
	}
	if got := svc.teamLineup(context.Background(), 100, nil); got != "" {
		t.Fatalf("empty lineup = %q", got)
	}
}

func TestASettledTeamIsOrderedByTheRecordedPositions(t *testing.T) {
	// Tags alone would put the Marksman bot; Riot says it went top.
	svc := &Service{Champions: fakeChampionData{
		names: map[int]string{1: "Ashe", 2: "Garen", 3: "Lux", 4: "Vi", 5: "Thresh"},
		tags:  map[int][]string{1: {"Marksman"}, 2: {"Fighter"}, 3: {"Mage"}, 4: {"Fighter"}, 5: {"Support"}},
	}}
	team := []domain.RiotParticipant{
		{ChampionID: 2, TeamID: 100, Position: "BOTTOM"}, {ChampionID: 5, TeamID: 100, Position: "UTILITY"}, {ChampionID: 4, TeamID: 100, Position: "JUNGLE"},
		{ChampionID: 3, TeamID: 100, Position: "MIDDLE"}, {ChampionID: 1, TeamID: 100, Position: "TOP"},
	}
	if got, want := svc.teamLineup(context.Background(), 100, team), "⬛ TOP  JG  MID  BOT  SUP\n🟦 Ashe  Vi  Lux  Garen  Thresh"; got != want {
		t.Fatalf("lineup = %q, want %q", got, want)
	}
}
func TestALiveTeamIsOrderedByPlayRatesOverTags(t *testing.T) {
	// Both are tagged Assassin/Fighter; only play rates tell top from mid.
	svc := &Service{Champions: fakeChampionData{
		names: map[int]string{1: "Yone", 2: "Jungle", 3: "Riven", 4: "Bot", 5: "Support"},
		tags:  map[int][]string{1: {"Assassin", "Fighter"}, 2: {"Fighter"}, 3: {"Fighter", "Assassin"}, 4: {"Marksman"}, 5: {"Support"}},
		rates: map[int][5]float64{1: {2, 0, 6, 0, 0}, 3: {5, 0, 0.5, 0, 0}},
	}}
	team := []domain.RiotParticipant{
		{ChampionID: 1, TeamID: 100}, {ChampionID: 3, TeamID: 100}, {ChampionID: 2, TeamID: 100, Spell1ID: 11}, {ChampionID: 4, TeamID: 100}, {ChampionID: 5, TeamID: 100},
	}
	if got, want := svc.teamLineup(context.Background(), 100, team), "⬛ TOP  JG  MID  BOT  SUP\n🟦 Riven  Jungle  Yone  Bot  Support"; got != want {
		t.Fatalf("lineup = %q, want %q", got, want)
	}
}
func TestAPartlyRecordedTeamIsStillGuessed(t *testing.T) {
	svc := &Service{Champions: fakeChampionData{
		names: map[int]string{1: "Top", 2: "Jungle", 3: "Mid", 4: "Bot", 5: "Support"},
		tags:  map[int][]string{1: {"Fighter"}, 2: {"Fighter"}, 3: {"Mage"}, 4: {"Marksman"}, 5: {"Support"}},
	}}
	team := []domain.RiotParticipant{
		{ChampionID: 4, TeamID: 100, Position: "BOTTOM"}, {ChampionID: 5, TeamID: 100}, {ChampionID: 2, TeamID: 100, Spell1ID: 11}, {ChampionID: 3, TeamID: 100}, {ChampionID: 1, TeamID: 100},
	}
	if got, want := svc.teamLineup(context.Background(), 100, team), "⬛ TOP  JG  MID  BOT  SUP\n🟦 Top  Jungle  Mid  Bot  Support"; got != want {
		t.Fatalf("lineup = %q, want %q", got, want)
	}
}

func TestTeamLineupInfersNormalRoleOrder(t *testing.T) {
	svc := &Service{Champions: fakeChampionData{
		names: map[int]string{1: "Top", 2: "Jungle", 3: "Mid", 4: "Bot", 5: "Support"},
		tags: map[int][]string{
			1: {"Fighter"}, 2: {"Fighter"}, 3: {"Mage"}, 4: {"Marksman"}, 5: {"Support"},
		},
	}}
	team := []domain.RiotParticipant{
		{ChampionID: 4, TeamID: 100}, {ChampionID: 5, TeamID: 100}, {ChampionID: 2, TeamID: 100, Spell1ID: 11}, {ChampionID: 3, TeamID: 100}, {ChampionID: 1, TeamID: 100},
	}
	if got, want := svc.teamLineup(context.Background(), 100, team), "⬛ TOP  JG  MID  BOT  SUP\n🟦 Top  Jungle  Mid  Bot  Support"; got != want {
		t.Fatalf("lineup = %q, want %q", got, want)
	}
}

func TestRoleEmojiMentionsCacheAndFallBack(t *testing.T) {
	clock := &fixedClock{t: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	fake := &fakeDiscord{}
	emojis := &RoleEmojis{Discord: fake, Clock: clock}
	mentions := emojis.Mentions(context.Background())
	if got, want := len(mentions), len(roleOrder); got != want || fake.createEmojiCalls != want {
		t.Fatalf("mentions = %q; created %d role emojis", mentions, fake.createEmojiCalls)
	}
	if mentions[0] != "<:ddbm_role_top:emoji-1>" || mentions[4] != "<:ddbm_role_support:emoji-5>" {
		t.Fatalf("mentions = %q", mentions)
	}
	_ = emojis.Mentions(context.Background())
	if fake.createEmojiCalls != len(roleOrder) {
		t.Fatalf("created %d role emojis after cache hit", fake.createEmojiCalls)
	}
	if got := (&RoleEmojis{}).Mentions(context.Background()); len(got) != len(roleOrder) || got[0] != "" {
		t.Fatalf("empty role emoji fallback = %q", got)
	}
}

func TestChampionEmojiMentionCachesSeedsAndBacksOff(t *testing.T) {
	clock := &fixedClock{t: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	champions := fakeChampionData{slugs: map[int]string{62: "MonkeyKing"}, icons: map[int][]byte{62: {1}}}
	fake := &fakeDiscord{}
	emojis := &ChampionEmojis{Discord: fake, Champions: champions, Clock: clock}
	if got := emojis.Mention(context.Background(), 62); got != "<:MonkeyKing:emoji-1>" {
		t.Fatalf("first mention = %q", got)
	}
	if got := emojis.Mention(context.Background(), 62); got != "<:MonkeyKing:emoji-1>" || fake.createEmojiCalls != 1 {
		t.Fatalf("cached mention = %q, calls = %d", got, fake.createEmojiCalls)
	}
	seeded := &ChampionEmojis{Discord: &fakeDiscord{applicationEmojis: []ports.Emoji{{ID: "existing", Name: "MonkeyKing"}}}, Champions: champions, Clock: clock}
	if got := seeded.Mention(context.Background(), 62); got != "<:MonkeyKing:existing>" {
		t.Fatalf("seeded mention = %q", got)
	}
	failing := &fakeDiscord{createEmojiErr: errors.New("nope")}
	backedOff := &ChampionEmojis{Discord: failing, Champions: champions, Clock: clock}
	_ = backedOff.Mention(context.Background(), 62)
	_ = backedOff.Mention(context.Background(), 62)
	if failing.createEmojiCalls != 1 {
		t.Fatalf("failed calls = %d", failing.createEmojiCalls)
	}
	clock.advance(championEmojiBackoff + time.Second)
	_ = backedOff.Mention(context.Background(), 62)
	if failing.createEmojiCalls != 2 {
		t.Fatalf("retry calls = %d", failing.createEmojiCalls)
	}
}
