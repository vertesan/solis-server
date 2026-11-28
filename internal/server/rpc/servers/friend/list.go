package friend

import (
	"context"
	"github.com/vertesan/solis-server/internal/db/store/opuser"

	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/server/rpc/servers/internal/viber"
)

func (s *FriendServer) List(ctx context.Context, _ *papi.Empty) (*papi.FriendListResponse, error) {
	profiles, err := listed(ctx, opuser.Friends)
	if err != nil {
		return nil, err
	}
	return &papi.FriendListResponse{
		Profiles:       profiles,
		CommonResponse: viber.NewCommonResponse(nil),
	}, nil
}
