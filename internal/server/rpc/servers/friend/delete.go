package friend

import (
	"context"
	"errors"
	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"github.com/vertesan/solis-server/internal/db/transaction"
	"go.mongodb.org/mongo-driver/v2/mongo"

	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/server/rpc/servers/internal/viber"
)

func (s *FriendServer) Delete(ctx context.Context, req *papi.FriendDeleteRequest) (*papi.FriendDeleteResponse, error) {
	self := viber.GetSuid(ctx).String()
	err := transaction.WithTransaction(ctx, func(ctx context.Context) (any, error) {
		if err := opuser.LockSocialAccounts(ctx, self); err != nil {
			return nil, err
		}
		limits, err := setting(ctx)
		if err != nil {
			return nil, err
		}
		if len(req.GetUserIds()) > int(limits.FriendLimit) {
			return nil, viber.InvalidArgumentf("too many friend IDs")
		}
		ids := make([]string, 0, len(req.GetUserIds()))
		for _, key := range req.GetUserIds() {
			p, err := opuser.FindSocialPublic(ctx, key)
			if errors.Is(err, mongo.ErrNoDocuments) {
				continue
			}
			if err != nil {
				return nil, err
			}
			ids = append(ids, p.ServerUserId)
		}
		_, err = opuser.RemoveFriendEdges(ctx, self, opuser.Friends, ids)
		return nil, err
	})
	if err != nil {
		return nil, err
	}
	return &papi.FriendDeleteResponse{CommonResponse: viber.NewCommonResponse(nil)}, nil
}
