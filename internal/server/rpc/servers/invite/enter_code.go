package invite

import (
	"context"
	"github.com/google/uuid"
	"github.com/vertesan/solis-server/internal/db/store/opmaster"
	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"github.com/vertesan/solis-server/internal/db/transaction"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/proto/penum"
	"github.com/vertesan/solis-server/internal/proto/ptransaction"
	"github.com/vertesan/solis-server/internal/server/rpc/servers/internal/viber"
	"time"
)

func (s *InviteServer) EnterCode(ctx context.Context, req *papi.InviteEnterCodeRequest) (*papi.InviteEnterCodeResponse, error) {
	if req.GetInviteCode() == "" {
		return nil, viber.InvalidArgumentf("inviteCode required")
	}
	self := viber.GetSuid(ctx).String()
	var response *papi.InviteEnterCodeResponse
	err := transaction.WithTransaction(ctx, func(ctx context.Context) (any, error) {
		now := time.Now().UnixMilli()
		host, err := opuser.FindSocialPublic(ctx, req.InviteCode)
		if err != nil {
			return nil, err
		}
		if host.ServerUserId == self {
			return nil, viber.InvalidArgumentf("cannot enter own code")
		}
		if err := opuser.LockSocialAccounts(ctx, self, host.ServerUserId); err != nil {
			return nil, err
		}
		if err := viber.RequireFunctionUnlocked(ctx, self, penum.FunctionLockType_FunctionLockType_Invite); err != nil {
			return nil, err
		}
		if err := viber.RequireFunctionUnlocked(ctx, host.ServerUserId, penum.FunctionLockType_FunctionLockType_InviteHost); err != nil {
			return nil, err
		}
		setting, err := opmaster.FindInviteSetting(ctx)
		if err != nil {
			return nil, err
		}
		u, err := opuser.FindUser(ctx, self)
		if err != nil {
			return nil, err
		}
		previous, err := opuser.InvitedBy(ctx, self)
		if err != nil {
			return nil, err
		}
		if previous != nil || u.InviteHostUserId != "" && u.InviteHostUserId != "00000000" {
			return nil, viber.FailedPreconditionf("invitation already used")
		}
		since := max(u.GameStartTime, u.ComebackStartTime)
		if since <= 0 || now-since >= int64(setting.GuestCodeEnterAllowDays)*24*time.Hour.Milliseconds() {
			return nil, viber.FailedPreconditionf("invitation entry period ended")
		}
		list, err := guests(ctx, host.ServerUserId, now)
		if err != nil {
			return nil, err
		}
		if len(list) >= int(setting.HostGuestLimit) {
			return nil, viber.FailedPreconditionf("inviter guest limit reached")
		}
		if err := forbidCycle(ctx, host.ServerUserId, self); err != nil {
			return nil, err
		}
		if err := opuser.SaveInviteLink(ctx, &opuser.InviteLink{Guest: self, Host: host.ServerUserId, InvitedAt: now}); err != nil {
			return nil, err
		}
		u.InviteHostUserId = host.PublicUserId
		if err := opuser.UpsertUser(ctx, self, u); err != nil {
			return nil, err
		}
		updated := &papi.UpdatedData{User: u}
		resources, err := viber.ResolveRewardResources(ctx, setting.GuestRewardId, 1)
		if err != nil {
			return nil, err
		}
		for _, r := range resources {
			if err := opuser.UpsertUserGift(ctx, self, &ptransaction.UserGift{GiftId: uuid.NewString(), Message: "マネージャー招待報酬", ResourceType: r.ResourceType, ResourceId: r.ResourceId, Amount: int64(r.Amount), PostedTime: now}); err != nil {
				return nil, err
			}
		}
		if err := viber.EnsureGachaGiftNotification(ctx, self, updated); err != nil {
			return nil, err
		}
		response = &papi.InviteEnterCodeResponse{CommonResponse: viber.NewCommonResponse(updated)}
		return nil, nil
	})
	if err != nil {
		return nil, viber.GameplayError(err)
	}
	return response, nil
}
