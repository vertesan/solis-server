package viber

import (
	"context"
	"time"

	"github.com/vertesan/solis-server/internal/db/store/opmaster"
	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"github.com/vertesan/solis-server/internal/makino/salary"
	"github.com/vertesan/solis-server/internal/makino/union"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/proto/ptransaction"
	"math"
)

func CurrentGvgInfo(ctx context.Context, suid string, now int64) (*papi.CurrentGvgInfo, error) {
	s := union.At(now)
	if !s.Active() {
		return nil, nil
	}
	user, err := opuser.FindUser(ctx, suid)
	if err != nil {
		return nil, err
	}
	if user.GuildId == "" {
		return nil, nil
	}
	row, err := opuser.FindGvgSeason(ctx, suid, s.Number)
	if err != nil {
		return nil, err
	}
	return &papi.CurrentGvgInfo{GvgSeason: s.Info(), IsRemainingChallenge: row == nil || !row.Challenged[s.Match-1]}, nil
}
func gvgRankReward(rank, percent int32, tiers []*papi.GvgRankingRewardInfo) *papi.GvgRankingRewardInfo {
	for _, r := range tiers {
		if (r.RankFrom > 0 && rank <= r.RankFrom) || (r.RankFrom == 0 && percent <= r.RankRateFromPercent) {
			return r
		}
	}
	return nil
}

// ReceiveEndedGvgSeason settles one outstanding season per Home/Enter. The
// caller's transaction atomically records settlement, resources and standings.
func ReceiveEndedGvgSeason(ctx context.Context, suid string, now int64, updated *papi.UpdatedData) (*papi.GvgRewardResultInfo, error) {
	current := union.At(now)
	last := current.Number
	if now < current.AggregateEnd() {
		last--
	}
	row, err := opuser.OldestUnsettledGvg(ctx, suid, last)
	if err != nil || row == nil {
		return nil, err
	}
	season := union.FromNumber(row.Season)
	board, err := union.Standings(ctx, season, row.DivisionID)
	if err != nil {
		return nil, err
	}
	guild := board.Results[row.GuildID]
	if guild == nil {
		return nil, FailedPreconditionf("union season guild is missing")
	}
	rank, percent, err := opuser.GvgRank(ctx, row)
	if err != nil {
		return nil, err
	}
	result := &papi.GvgRewardResultInfo{Name: season.Info().Name, Point: row.TotalPoint, Rank: rank, RankRate: percent, GuildRank: guild.SeasonRank}
	catalog := union.Catalog()
	grant := func(id string) ([]*ptransaction.Reward, error) {
		resources, err := ResolveRewardResources(ctx, id, 1)
		if err != nil {
			return nil, err
		}
		var rewards []*ptransaction.Reward
		for _, r := range resources {
			if _, err := GrantExchangeRewards(ctx, suid, r, updated); err != nil {
				return nil, err
			}
			rewards = append(rewards, &ptransaction.Reward{ResourceType: r.ResourceType, ResourceId: r.ResourceId, Amount: int64(r.Amount)})
		}
		return rewards, nil
	}
	if tier := gvgRankReward(rank, percent, catalog.RankingRewards); tier != nil {
		result.RankingRewards, err = grant(tier.RewardId)
		if err != nil {
			return nil, err
		}
		if tier.HierarchyVariablePoint != 0 {
			result.HierarchyChangeInfo, err = GrantCompetitiveHierarchyChange(ctx, row.SUID, tier.HierarchyVariablePoint, updated)
			if err != nil {
				return nil, err
			}
		}
	}
	for _, tier := range catalog.GuildRankingRewards {
		if tier.RankFrom == guild.SeasonRank {
			result.GuildRankingRewards, err = grant(tier.RewardId)
			if err != nil {
				return nil, err
			}
			break
		}
	}
	row.Settled = true
	return result, opuser.SaveGvgSeason(ctx, row)
}

// GrantCompetitiveHierarchyChange applies the seasonal change to variable
// Venus points. Losses stop at zero, and the two displayed grades are
// calculated against the real division standings before and after the award.
func GrantCompetitiveHierarchyChange(ctx context.Context, suid string, amount int64, updated *papi.UpdatedData) (*papi.HierarchyChangeInfo, error) {
	h, err := opuser.FindUserHierarchy(ctx, suid)
	if err != nil {
		return nil, err
	}
	total, err := HierarchyTotalPoint(h)
	if err != nil {
		return nil, err
	}
	oldRank, err := DivisionRank(ctx, opuser.HierarchyBoard, "", suid, total)
	if err != nil {
		return nil, err
	}
	grades, err := opmaster.FindAllHierarchyDetailGrades(ctx)
	if err != nil {
		return nil, err
	}
	before, err := ResolveHierarchyDetailGrade(grades, total, oldRank)
	if err != nil {
		return nil, err
	}
	amount = max(amount, -h.CurrentVariablePoint)
	if amount > 0 && total > math.MaxInt64-amount {
		return nil, FailedPreconditionf("competitive hierarchy points overflow")
	}
	now := time.Now()
	h.CurrentVariablePoint += amount
	h.BestTotalPoint = max(h.BestTotalPoint, total+amount)
	h.CurrentPointUpdateDatetime = now.UnixMilli()
	if err := opuser.UpsertUserHierarchy(ctx, suid, h); err != nil {
		return nil, err
	}
	rank, err := DivisionRank(ctx, opuser.HierarchyBoard, "", suid, total+amount)
	if err != nil {
		return nil, err
	}
	after, state, _, err := ReconcileHierarchyNotification(ctx, suid, rank)
	if err != nil {
		return nil, err
	}
	updated.Hierarchy = state
	if err := salary.RefreshSnapshot(ctx, suid, now); err != nil {
		return nil, err
	}
	return &papi.HierarchyChangeInfo{OldDetailGradeId: before.Id, NewDetailGradeId: after.CurrentDetailGradeId, AddHierarchyPoint: amount, CurrentRank: rank}, nil
}
