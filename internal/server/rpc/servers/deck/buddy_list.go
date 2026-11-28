package deck

import (
	"context"
	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/server/rpc/servers/internal/viber"
)

func (s *DeckServer) BuddyList(ctx context.Context, _ *papi.Empty) (*papi.DeckBuddyListResponse, error) {
	self := viber.GetSuid(ctx).String()
	friends, err := opuser.FriendIDs(ctx, self, opuser.Friends)
	if err != nil {
		return nil, err
	}
	other, err := opuser.RecommendBuddyUsers(ctx, append([]string{self}, friends...), 3)
	if err != nil {
		return nil, err
	}
	rows, err := opuser.SocialProfiles(ctx, append(append([]string(nil), friends...), other...))
	if err != nil {
		return nil, err
	}
	project := func(ids []string) []*papi.DeckBuddyUserCardInfo {
		var result []*papi.DeckBuddyUserCardInfo
		for _, id := range ids {
			if r := rows[id]; r != nil && r.BuddyCard != nil {
				result = append(result, &papi.DeckBuddyUserCardInfo{UserId: r.Public.PublicUserId, ManagerName: r.User.Name, UserCard: r.BuddyCard})
			}
		}
		return result
	}
	return &papi.DeckBuddyListResponse{FriendBuddyUserCardInfos: project(friends), NotFriendBuddyUserCardInfos: project(other), CommonResponse: viber.NewCommonResponse(nil)}, nil
}
