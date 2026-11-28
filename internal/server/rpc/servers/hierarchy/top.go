package hierarchy

import (
	"context"

	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"github.com/vertesan/solis-server/internal/db/transaction"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/server/rpc/servers/internal/viber"
)

func (s *HierarchyServer) Top(ctx context.Context, _ *papi.Empty) (*papi.HierarchyTopResponse, error) {
	suid := viber.GetSuid(ctx).String()
	var response *papi.HierarchyTopResponse
	err := transaction.WithTransaction(ctx, func(ctx context.Context) (any, error) {
		overview, err := loadHierarchyOverview(ctx, suid)
		if err != nil {
			return nil, err
		}
		ids := []string{}
		for _, id := range overview.first {
			if id != "" {
				ids = append(ids, id)
			}
		}
		profiles, err := viber.LoadPublicProfiles(ctx, ids)
		if err != nil {
			return nil, err
		}
		receivedRewards := hierarchyStringSet(overview.hierarchy.GetReceivedRewardIds())
		receivedDivisionRewards := hierarchyStringSet(overview.hierarchy.GetReceivedDivisionRewardIds())

		rewardInfos := make([]*papi.HierarchyRewardInfo, 0, len(overview.rewards))
		for _, reward := range overview.rewards {
			_, received := receivedRewards[reward.GetId()]
			rewardInfos = append(rewardInfos, &papi.HierarchyRewardInfo{
				HierarchyRewardId: reward.GetId(),
				CanReceive:        overview.rewardReached[reward.GetId()],
				HaveReceived:      received,
			})
		}

		divisionRewardInfos := make([]*papi.HierarchyDivisionRewardInfo, 0, len(overview.divisionRewards))
		for _, reward := range overview.divisionRewards {
			reached := overview.divisionRewardReached[reward.GetId()]
			_, received := receivedDivisionRewards[reward.GetId()]
			var firstUserInfo *papi.ProfileInfo
			if reached {
				firstUserInfo = profiles[overview.first[reward.Id]]
			}
			divisionRewardInfos = append(divisionRewardInfos, &papi.HierarchyDivisionRewardInfo{
				HierarchyDivisionRewardId: reward.GetId(),
				CanReceive:                reached,
				HaveReceived:              received,
				FirstUserInfo:             firstUserInfo,
			})
		}

		var updated *papi.UpdatedData
		if overview.hierarchyChanged {
			if err := opuser.UpsertUserHierarchy(ctx, suid, overview.hierarchy); err != nil {
				return nil, err
			}
			updated = &papi.UpdatedData{Hierarchy: overview.hierarchy}
		}
		if err := persistHierarchyNotification(ctx, suid, overview); err != nil {
			return nil, err
		}
		user, err := opuser.FindUser(ctx, suid)
		if err != nil {
			return nil, err
		}
		var names []string
		if grade := overview.strongest; grade != nil {
			limit := 100
			if grade.RequiredHierarchyRank > 0 {
				limit = min(limit, int(grade.RequiredHierarchyRank))
			}
			leaders, err := opuser.HierarchyBoard.Leaders(ctx, user.DivisionId, "", grade.RequiredHierarchyPoint, limit, nil)
			if err != nil {
				return nil, err
			}
			for _, leader := range leaders {
				names = append(names, leader.Name)
			}
		}
		response = &papi.HierarchyTopResponse{
			UserHierarchyInfo: &papi.UserHierarchyInfo{
				CurrentDetailGradeId: overview.currentGrade.GetId(),
				CurrentRank:          overview.currentRank,
				CurrentPoint:         overview.currentPoint,
			},
			RewardInfos:           rewardInfos,
			DivisionRewardInfos:   divisionRewardInfos,
			HighestGradeUserNames: names,
			CommonResponse:        viber.NewCommonResponse(updated),
		}
		return nil, nil
	})
	if err != nil {
		return nil, viber.GameplayError(err)
	}
	return response, nil
}
