package friend

import (
	"context"
	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"github.com/vertesan/solis-server/internal/db/transaction"

	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/server/rpc/servers/internal/viber"
)

func (s *FriendServer) CancelAll(ctx context.Context, _ *papi.Empty) (*papi.FriendCancelAllResponse, error) {
	self := viber.GetSuid(ctx).String()
	err := transaction.WithTransaction(ctx, func(ctx context.Context) (any, error) {
		if err := opuser.LockSocialAccounts(ctx, self); err != nil {
			return nil, err
		}
		_, err := opuser.RemoveFriendEdges(ctx, self, opuser.OutgoingOffers, nil)
		return nil, err
	})
	if err != nil {
		return nil, err
	}
	return &papi.FriendCancelAllResponse{CommonResponse: viber.NewCommonResponse(nil)}, nil
}
