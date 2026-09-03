package domain

import (
	"encoding/json"
	"strconv"
)

// Record names one of the three betting records. They are deliberately
// derived only from League markets the Riot poller resolved by itself: props
// and admin resolutions must not be able to move a record.
type Record string

const (
	RecordOracle     Record = "oracle"
	RecordHotHand    Record = "hot_hand"
	RecordHighRoller Record = "high_roller"
)

// Records lists the records in display order.
func Records() []Record { return []Record{RecordOracle, RecordHotHand, RecordHighRoller} }

func (r Record) Title() string {
	switch r {
	case RecordOracle:
		return "The Oracle"
	case RecordHotHand:
		return "Hot Hand"
	case RecordHighRoller:
		return "High Roller"
	}
	return string(r)
}

// RecordPick is one settled, eligible bet. Profit is signed: a losing pick
// contributes its negative stake.
type RecordPick struct {
	UserID   string
	MarketID string
	Won      bool
	Stake    int64
	Profit   int64
}

// RecordCandidate is a computed record winner.
type RecordCandidate struct {
	Record  Record
	UserID  string
	Metric  int64
	Details string
}

// recentWindow is how many of a member's most recent picks the accuracy
// record considers, and minimumRecent is how many they need before they can
// hold it at all.
const (
	recentWindow  = 10
	minimumRecent = 5
	minimumStreak = 2
)

type recordStats struct {
	userID                  string
	wins, picks             int
	recentWins, recentPicks int
	streak                  int
	netProfit               int64
}

// CalculateRecords returns the qualifying holder of each record, or no entry
// for a record nobody qualifies for. picks must be newest-first.
func CalculateRecords(picks []RecordPick) map[Record]RecordCandidate {
	byUser := map[string][]RecordPick{}
	order := []string{}
	for _, p := range picks {
		if _, seen := byUser[p.UserID]; !seen {
			order = append(order, p.UserID)
		}
		byUser[p.UserID] = append(byUser[p.UserID], p)
	}
	candidates := make([]recordStats, 0, len(order))
	for _, userID := range order {
		candidates = append(candidates, statsFor(userID, byUser[userID]))
	}
	out := map[Record]RecordCandidate{}
	for _, record := range Records() {
		if winner, ok := best(candidates, record); ok {
			out[record] = winner
		}
	}
	return out
}

func statsFor(userID string, picks []RecordPick) recordStats {
	s := recordStats{userID: userID, picks: len(picks)}
	streaking := true
	for i, p := range picks {
		if p.Won {
			s.wins++
		} else {
			streaking = false
		}
		if streaking && p.Won {
			s.streak++
		}
		if i < recentWindow {
			s.recentPicks++
			if p.Won {
				s.recentWins++
			}
		}
		s.netProfit += p.Profit
	}
	return s
}

func best(candidates []recordStats, record Record) (RecordCandidate, bool) {
	eligible := candidates[:0:0]
	for _, c := range candidates {
		if qualifies(c, record) {
			eligible = append(eligible, c)
		}
	}
	if len(eligible) == 0 {
		return RecordCandidate{}, false
	}
	winner := eligible[0]
	for _, c := range eligible[1:] {
		if better(c, winner, record) {
			winner = c
		}
	}
	return RecordCandidate{
		Record: record, UserID: winner.userID, Metric: metric(winner, record), Details: details(winner),
	}, true
}

func qualifies(c recordStats, record Record) bool {
	switch record {
	case RecordOracle:
		return c.recentPicks >= minimumRecent
	case RecordHotHand:
		return c.streak >= minimumStreak
	case RecordHighRoller:
		return c.netProfit > 0
	}
	return false
}

func metric(c recordStats, record Record) int64 {
	switch record {
	case RecordOracle:
		return int64(c.recentWins) * 10000 / int64(c.recentPicks)
	case RecordHotHand:
		return int64(c.streak)
	case RecordHighRoller:
		return c.netProfit
	}
	return 0
}

// better walks the tiebreak chain: the record's own metric, then overall
// accuracy, volume, and profit. The lowest Discord snowflake settles a total
// tie so the holder does not flap between two equally-qualified members.
func better(candidate, current recordStats, record Record) bool {
	comparisons := []int{
		primaryOrder(candidate, current, record),
		ratioOrder(candidate.wins, candidate.picks, current.wins, current.picks),
		compare(int64(candidate.picks), int64(current.picks)),
		compare(candidate.netProfit, current.netProfit),
		snowflakeOrder(candidate.userID, current.userID),
	}
	for _, c := range comparisons {
		if c != 0 {
			return c > 0
		}
	}
	return false
}

func primaryOrder(a, b recordStats, record Record) int {
	switch record {
	case RecordOracle:
		return ratioOrder(a.recentWins, a.recentPicks, b.recentWins, b.recentPicks)
	case RecordHotHand:
		return compare(int64(a.streak), int64(b.streak))
	case RecordHighRoller:
		return compare(a.netProfit, b.netProfit)
	}
	return 0
}

func ratioOrder(aNum, aDen, bNum, bDen int) int {
	return compare(int64(aNum)*int64(bDen), int64(bNum)*int64(aDen))
}

func compare(a, b int64) int {
	switch {
	case a > b:
		return 1
	case a < b:
		return -1
	}
	return 0
}

// snowflakeOrder prefers the lower Discord ID; non-numeric IDs sort last so a
// test fixture cannot outrank a real member.
func snowflakeOrder(a, b string) int {
	an, aErr := strconv.ParseInt(a, 10, 64)
	bn, bErr := strconv.ParseInt(b, 10, 64)
	switch {
	case aErr == nil && bErr == nil:
		return compare(bn, an)
	case aErr == nil:
		return 1
	case bErr == nil:
		return -1
	}
	if a == b {
		return 0
	}
	if a < b {
		return 1
	}
	return -1
}

func details(c recordStats) string {
	payload, err := json.Marshal(map[string]int64{
		"eligible_wins":       int64(c.wins),
		"eligible_picks":      int64(c.picks),
		"eligible_net_profit": c.netProfit,
		"recent_wins":         int64(c.recentWins),
		"recent_picks":        int64(c.recentPicks),
		"active_streak":       int64(c.streak),
	})
	if err != nil {
		return "{}"
	}
	return string(payload)
}
