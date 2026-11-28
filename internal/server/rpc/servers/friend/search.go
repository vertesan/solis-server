package friend

import (
	"context"
	"github.com/vertesan/solis-server/internal/db/store/opuser"

	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/server/rpc/servers/internal/viber"
)

func (s *FriendServer) Search(ctx context.Context, _ *papi.Empty) (*papi.FriendSearchResponse, error) {
	self := viber.GetSuid(ctx).String()
	exclude := []string{self}
	for _, kind := range []opuser.FriendListKind{opuser.Friends, opuser.OutgoingOffers, opuser.IncomingOffers} {
		ids, err := opuser.FriendIDs(ctx, self, kind)
		if err != nil {
			return nil, err
		}
		exclude = append(exclude, ids...)
	}
	ids, err := opuser.RecommendUsers(ctx, exclude, 50)
	if err != nil {
		return nil, err
	}
	profiles, err := viber.SortedProfiles(ctx, ids)
	if err != nil {
		return nil, err
	}
	return &papi.FriendSearchResponse{
		Profiles:       profiles,
		CommonResponse: viber.NewCommonResponse(nil),
	}, nil
}
