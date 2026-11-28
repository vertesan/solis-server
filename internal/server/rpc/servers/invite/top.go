package invite

import (
	"context"
	"github.com/vertesan/solis-server/internal/db/store/opsolis"
	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"github.com/vertesan/solis-server/internal/db/transaction"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/server/rpc/servers/internal/viber"
	"time"
)

func (s *InviteServer) Top(ctx context.Context, _ *papi.Empty) (*papi.InviteTopResponse, error) {
	self := viber.GetSuid(ctx).String()
	var response *papi.InviteTopResponse
	err := transaction.WithTransaction(ctx, func(ctx context.Context) (any, error) {
		pub, err := opuser.FindUserPublic(ctx, self)
		if err != nil {
			return nil, err
		}
		invite, err := opuser.EnsureUserInvite(ctx, self, pub.PublicUserId)
		if err != nil {
			return nil, err
		}
		response = &papi.InviteTopResponse{InviteCode: invite.InviteCode, ReceivedHostRewardTotalAmount: invite.ReceivedHostRewardTotalAmount, CommonResponse: viber.NewCommonResponse(nil)}
		catalog, err := opsolis.FindNoticeCatalog(ctx)
		if err != nil {
			return nil, err
		}
		for _, n := range catalog.Notices {
			if n.Id == "info-news-invite-howto" {
				response.NoticeInfo = n
				break
			}
		}
		rows, err := guests(ctx, self, time.Now().UnixMilli())
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			response.GuestInfos = append(response.GuestInfos, &papi.InviteGuestInfo{UserId: r.profile.Public.PublicUserId, Name: r.profile.User.Name, BuddyCardInfo: viber.PublicProfileInfo(r.profile).BuddyCardInfo, InvitedTime: r.link.InvitedAt, ReceivedHostRewardIds: r.link.Received, ClearQuestMainAreaCount: r.clears})
		}
		return nil, nil
	})
	if err != nil {
		return nil, viber.GameplayError(err)
	}
	return response, nil
}
