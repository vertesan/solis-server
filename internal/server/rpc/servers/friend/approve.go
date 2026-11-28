package friend

import (
	"context"
	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/proto/penum"
	"github.com/vertesan/solis-server/internal/server/rpc/servers/internal/viber"
	"time"
)

func (s *FriendServer) Approve(ctx context.Context, req *papi.FriendApproveRequest) (*papi.FriendApproveResponse, error) {
	var resp *papi.FriendApproveResponse
	err := changeFriend(ctx, req.GetUserId(), func(ctx context.Context, self, other string, e *opuser.FriendEdge) error {
		resp = &papi.FriendApproveResponse{CommonResponse: viber.NewCommonResponse(nil)}
		if e == nil || e.Accepted || e.To != self {
			resp.IsOfferDeleted = true
			resp.IsAccountDeleted = other == ""
			return nil
		}
		limits, err := setting(ctx)
		if err != nil {
			return err
		}
		for _, id := range []string{self, other} {
			count, err := opuser.FriendCount(ctx, id, opuser.Friends)
			if err != nil {
				return err
			}
			if count >= int64(limits.FriendLimit) {
				resp.IsFriendLimit = id == self
				resp.IsTargetFriendLimit = id == other
				return nil
			}
		}
		if err := opuser.SaveFriendEdge(ctx, e.From, e.To, true); err != nil {
			return err
		}
		for _, id := range []string{self, other} {
			missions, err := viber.AdvanceUserMissions(ctx, id, penum.MissionType_MissionType_FriendApproveTotalCount, 1)
			if err != nil {
				return err
			}
			if id == self {
				resp.CommonResponse.UpdatedData.Missions = missions
			}
		}
		if err := opuser.RecordFriendApproval(ctx, self, other, time.Now().UnixMilli()); err != nil {
			return err
		}
		resp.Approved = true
		return nil
	})
	if err != nil {
		return nil, viber.GameplayError(err)
	}
	return resp, nil
}
