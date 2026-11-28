package friend

import (
	"context"
	"github.com/vertesan/solis-server/internal/db/store/opuser"

	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/server/rpc/servers/internal/viber"
)

func (s *FriendServer) Reject(ctx context.Context, req *papi.FriendRejectRequest) (*papi.FriendRejectResponse, error) {
	response := &papi.FriendRejectResponse{CommonResponse: viber.NewCommonResponse(nil)}
	err := changeFriend(ctx, req.GetUserId(), func(ctx context.Context, self, other string, e *opuser.FriendEdge) error {
		response.IsOfferDeleted = true
		if other == "" {
			return nil
		}
		n, err := opuser.RemoveFriendEdges(ctx, self, opuser.IncomingOffers, []string{other})
		response.IsOfferDeleted = n == 0
		return err
	})
	if err != nil {
		return nil, err
	}
	return response, nil
}
