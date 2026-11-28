// Package competition provides the recurring calendar and public battle definitions.
// The official season list is server-side and does not ship in client master packs.
package competition

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"time"

	"github.com/vertesan/solis-server/internal/proto/papi"
)

//go:embed catalog.json
var data []byte
var Catalog struct {
	PvpQuest     *papi.LiveBattleQuestInfo
	PvpRewards   []*papi.PvpRewardInfo
	LeagueQuests [][2]*papi.LiveBattleQuestInfo
}

func init() {
	if err := json.Unmarshal(data, &Catalog); err != nil {
		panic(err)
	}
}

const DayMillis = int64(24 * time.Hour / time.Millisecond)
const leagueEpoch int64 = 1789311600000 // Monday 00:00 JST.
func Day(t int64) int64                 { return ((t+9*60*60*1000)/DayMillis)*DayMillis - 9*60*60*1000 }

func League(t int64) *papi.LeagueSeasonInfo {
	n := periods(Day(t)-leagueEpoch, 7*DayMillis)
	end := leagueEpoch + (n+1)*7*DayMillis
	idx := (n%int64(len(Catalog.LeagueQuests)) + int64(len(Catalog.LeagueQuests))) % int64(len(Catalog.LeagueQuests))
	quests := Catalog.LeagueQuests[idx]
	next := Catalog.LeagueQuests[(idx+1)%int64(len(Catalog.LeagueQuests))]
	return &papi.LeagueSeasonInfo{
		Id:                                fmt.Sprintf("league-season-%03d", 180+n),
		Name:                              fmt.Sprint(180 + n),
		PreId:                             fmt.Sprintf("league-season-%03d", 179+n),
		NextId:                            fmt.Sprintf("league-season-%03d", 181+n),
		EndTime:                           end - 1000,
		DeckABattleQuestInfo:              quests[0],
		DeckBBattleQuestInfo:              quests[1],
		NextSeasonDeckABattleQuestInfo:    next[0],
		NextSeasonDeckBBattleQuestInfo:    next[1],
		NextBattleStartTime:               CheckinDate(t) + 12*3600000,
		SkillActivationRateValidJoinCount: 1,
	}
}

// CheckinDate is the battle day for a check-in. From noon to 15:00 JST
// editing remains available for the next day; the noon lineup stays frozen.
func CheckinDate(t int64) int64 {
	day := Day(t)
	if t >= day+12*3600000 {
		return day + DayMillis
	}
	return day
}
func PvpReward(rows []*papi.PvpRewardInfo, rank int64) *papi.PvpRewardInfo {
	for _, r := range rows {
		if rank <= r.RankFrom {
			return r
		}
	}
	return rows[len(rows)-1]
}

// periods uses floor division so the week immediately before the anchor is
// correctly identified as a previous season for replay and result lookup.
func periods(elapsed, length int64) int64 {
	n := elapsed / length
	if elapsed%length < 0 {
		n--
	}
	return n
}
