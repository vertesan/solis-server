package friend

import (
	"context"
	"github.com/vertesan/solis-server/internal/db/store/opuser"

	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/server/rpc/servers/internal/viber"
)

func (s *FriendServer) ListApplied(ctx context.Context, _ *papi.Empty) (*papi.FriendListAppliedResponse, error) {
	profiles, err := listed(ctx, opuser.IncomingOffers)
	if err != nil {
		return nil, err
	}
	return &papi.FriendListAppliedResponse{
		Profiles:       profiles,
		CommonResponse: viber.NewCommonResponse(nil),
	}, nil
}
