package friend

import (
	"context"
	"github.com/vertesan/solis-server/internal/db/store/opuser"

	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/server/rpc/servers/internal/viber"
)

func (s *FriendServer) ListApplying(ctx context.Context, _ *papi.Empty) (*papi.FriendListApplyingResponse, error) {
	profiles, err := listed(ctx, opuser.OutgoingOffers)
	if err != nil {
		return nil, err
	}
	return &papi.FriendListApplyingResponse{
		Profiles:       profiles,
		CommonResponse: viber.NewCommonResponse(nil),
	}, nil
}
