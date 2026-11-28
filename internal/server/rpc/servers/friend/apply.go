package friend

import (
	"context"
	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/server/rpc/servers/internal/viber"
)

func (s *FriendServer) Apply(ctx context.Context, req *papi.FriendApplyRequest) (*papi.FriendApplyResponse, error) {
	var resp *papi.FriendApplyResponse
	err := changeFriend(ctx, req.GetUserId(), func(ctx context.Context, self, other string, e *opuser.FriendEdge) error {
		resp = &papi.FriendApplyResponse{CommonResponse: viber.NewCommonResponse(nil)}
		switch {
		case other == "":
			resp.IsAccountDeleted = true
		case e != nil && e.Accepted:
			resp.IsAlreadyFriend = true
		case e != nil && e.From == self:
			resp.IsAlreadyOffering = true
		case e != nil:
			resp.IsAlreadyOffered = true
		default:
			limits, err := setting(ctx)
			if err != nil {
				return err
			}
			count, err := opuser.FriendCount(ctx, other, opuser.IncomingOffers)
			if err != nil {
				return err
			}
			if count >= int64(limits.FriendOfferedLimit) {
				resp.IsTargetOfferedLimit = true
				return nil
			}
			count, err = opuser.FriendCount(ctx, self, opuser.OutgoingOffers)
			if err != nil {
				return err
			}
			if count >= int64(limits.FriendOfferLimit) {
				return viber.FailedPreconditionf("outgoing friend request limit reached")
			}
			resp.Applied = true
			return opuser.SaveFriendEdge(ctx, self, other, false)
		}
		return nil
	})
	if err != nil {
		return nil, viber.GameplayError(err)
	}
	return resp, nil
}
