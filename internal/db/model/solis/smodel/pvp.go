package smodel

import (
	"fmt"

	"github.com/vertesan/solis-server/internal/proto/papi"
)

const PermanentPvpID = "solis-pvp-permanent"

// PvP battle descriptors are served by Pvp/Top, not client master pack tables.
type PvpBattle struct {
	ID        string                    `bson:"_id"`
	Permanent bool                      `bson:"permanent"`
	Season    *papi.PvpSeasonInfo       `bson:"season"`
	Quest     *papi.LiveBattleQuestInfo `bson:"quest"`
	Rewards   []*papi.PvpRewardInfo     `bson:"rewards"`
}

func (b *PvpBattle) Validate() error {
	if b == nil || b.ID == "" || b.Season.GetId() != b.ID || b.Permanent != (b.ID == PermanentPvpID) {
		return fmt.Errorf("invalid PvP catalog identity")
	}
	s := b.Season
	if s.StartTime >= s.EndTime || s.AggregateEndTime < s.EndTime || s.ChallengeCount <= 0 {
		return fmt.Errorf("invalid dates or challenge limit on PvP battle %s", b.ID)
	}
	if b.Quest.GetMusicId() == "" || b.Quest.GetMusicChartPatternId() == "" || b.Quest.GetStageId() == "" || b.Quest.GetId() == "" || b.Quest.GetMaxCapacity() <= 0 || b.Quest.GetMentalThreshold() <= 0 {
		return fmt.Errorf("incomplete PvP quest %s", b.ID)
	}
	if len(b.Rewards) == 0 {
		return fmt.Errorf("missing PvP reward tiers on %s", b.ID)
	}
	var previous int64
	for _, tier := range b.Rewards {
		if tier.GetRankFrom() <= previous || tier.GetChallengeRewardId() == "" || tier.GetRankingRewardId() == "" {
			return fmt.Errorf("invalid PvP reward tiers on %s", b.ID)
		}
		previous = tier.RankFrom
	}
	return nil
}
