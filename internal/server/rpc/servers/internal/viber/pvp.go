package viber

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/vertesan/solis-server/internal/db/store/opsolis"
	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"github.com/vertesan/solis-server/internal/makino/competition"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/proto/penum"
	"github.com/vertesan/solis-server/internal/proto/ptransaction"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func CurrentPvpInfo(ctx context.Context, suid string, now int64) (*papi.QuestTopPvpInfo, error) {
	return pvpStatus(ctx, suid, now, true)
}
func pvpStatus(ctx context.Context, suid string, now int64, includeRank bool) (*papi.QuestTopPvpInfo, error) {
	out := &papi.QuestTopPvpInfo{}
	if err := RequireFunctionUnlocked(ctx, suid, penum.FunctionLockType_FunctionLockType_Pvp); err != nil {
		if status.Code(err) == codes.PermissionDenied {
			return out, nil
		}
		return nil, err
	}
	battle, err := opsolis.ActivePvpBattle(ctx, now)
	if err != nil || battle == nil {
		return out, err
	}
	season := battle.Season
	out.LatestPvpSeason = season
	if now > season.EndTime {
		return out, nil
	}
	out.RemainingChallengeCount = season.ChallengeCount
	row, err := opuser.FindPvpSeason(ctx, season.Id, suid)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	if competition.Day(now) == row.Day {
		out.RemainingChallengeCount = max(0, season.ChallengeCount-row.Used)
	}
	if includeRank {
		out.Rank, err = opuser.PvpRank(ctx, row)
	}
	return out, err
}
func HomePvp(ctx context.Context, suid string, now time.Time) (*papi.HomePvpInfo, error) {
	q, err := pvpStatus(ctx, suid, now.UnixMilli(), false)
	if err != nil || q.LatestPvpSeason == nil {
		return nil, err
	}
	return &papi.HomePvpInfo{LatestPvpSeason: q.LatestPvpSeason, RemainingChallengeCount: q.RemainingChallengeCount}, nil
}

// Claim an ended season only after its last battle. The read, reward and
// acknowledgement are part of Home/Enter's single transaction.
func ReceiveEndedPvpSeason(ctx context.Context, suid string, now int64, updated *papi.UpdatedData) (*papi.PvpRewardResultInfo, error) {
	row, err := opuser.UnclaimedPvpSeason(ctx, suid, now)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	rank, err := opuser.PvpRank(ctx, row)
	if err != nil {
		return nil, err
	}
	battle, err := opsolis.FindPvpBattle(ctx, row.Season)
	if errors.Is(err, mongo.ErrNoDocuments) {
		row.RewardReceived = true
		return nil, opuser.SavePvpSeason(ctx, row)
	}
	if err != nil {
		return nil, err
	}
	tier := competition.PvpReward(battle.Rewards, int64(rank))
	result := &papi.PvpRewardResultInfo{Name: strings.TrimPrefix(row.Season, "pvp-season-"), Point: row.Point, Rank: int64(rank)}
	resources, err := ResolveRewardResources(ctx, tier.RankingRewardId, 1)
	if err != nil {
		return nil, err
	}
	for _, r := range resources {
		if _, err := GrantExchangeRewards(ctx, suid, r, updated); err != nil {
			return nil, err
		}
		result.RankingRewards = append(result.RankingRewards, &ptransaction.Reward{ResourceType: r.ResourceType, ResourceId: r.ResourceId, Amount: int64(r.Amount)})
	}
	result.HierarchyChangeInfo, err = GrantCompetitiveHierarchyChange(ctx, suid, tier.HierarchyVariablePoint, updated)
	if err != nil {
		return nil, err
	}
	row.RewardReceived = true
	return result, opuser.SavePvpSeason(ctx, row)
}
