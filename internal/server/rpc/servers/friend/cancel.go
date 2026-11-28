package friend

import (
	"context"
	"github.com/vertesan/solis-server/internal/db/store/opuser"

	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/server/rpc/servers/internal/viber"
)

func (s *FriendServer) Cancel(ctx context.Context, req *papi.FriendCancelRequest) (*papi.FriendCancelResponse, error) {
	response := &papi.FriendCancelResponse{CommonResponse: viber.NewCommonResponse(nil)}
	err := changeFriend(ctx, req.GetUserId(), func(ctx context.Context, self, other string, e *opuser.FriendEdge) error {
		if other == "" {
			return nil
		}
		n, err := opuser.RemoveFriendEdges(ctx, self, opuser.OutgoingOffers, []string{other})
		_ = n
		return err
	})
	if err != nil {
		return nil, err
	}
	return response, nil
}
