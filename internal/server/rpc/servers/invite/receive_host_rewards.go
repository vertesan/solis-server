package invite

import (
	"context"
	"github.com/vertesan/solis-server/internal/db/store/opmaster"
	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"github.com/vertesan/solis-server/internal/db/transaction"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/proto/penum"
	"github.com/vertesan/solis-server/internal/proto/pmaster"
	"github.com/vertesan/solis-server/internal/server/rpc/servers/internal/viber"
	"slices"
	"time"
)

func (s *InviteServer) ReceiveHostRewards(ctx context.Context, req *papi.InviteReceiveHostRewardsRequest) (*papi.InviteReceiveHostRewardsResponse, error) {
	if len(req.GetUserIds()) == 0 {
		return nil, viber.InvalidArgumentf("guest IDs required")
	}
	self := viber.GetSuid(ctx).String()
	var response *papi.InviteReceiveHostRewardsResponse
	err := transaction.WithTransaction(ctx, func(ctx context.Context) (any, error) {
		if err := opuser.LockSocialAccounts(ctx, self); err != nil {
			return nil, err
		}
		if err := viber.RequireFunctionUnlocked(ctx, self, penum.FunctionLockType_FunctionLockType_InviteHost); err != nil {
			return nil, err
		}
		setting, err := opmaster.FindInviteSetting(ctx)
		if err != nil {
			return nil, err
		}
		if len(req.UserIds) > int(setting.HostGuestLimit) {
			return nil, viber.InvalidArgumentf("too many guests")
		}
		selected := make(map[string]bool, len(req.UserIds))
		for _, id := range req.UserIds {
			if id == "" || selected[id] {
				return nil, viber.InvalidArgumentf("invalid or duplicate guest")
			}
			selected[id] = true
		}
		pub, err := opuser.FindUserPublic(ctx, self)
		if err != nil {
			return nil, err
		}
		invite, err := opuser.EnsureUserInvite(ctx, self, pub.PublicUserId)
		if err != nil {
			return nil, err
		}
		tiers, err := opmaster.FindInviteHostRewards(ctx)
		if err != nil {
			return nil, err
		}
		rows, err := guests(ctx, self, time.Now().UnixMilli())
		if err != nil {
			return nil, err
		}
		var amount int64
		for _, r := range rows {
			if !selected[r.profile.Public.PublicUserId] {
				continue
			}
			delete(selected, r.profile.Public.PublicUserId)
			for _, tier := range tiers {
				left := int64(setting.HostRewardAmountLimit) - invite.ReceivedHostRewardTotalAmount - amount
				if left <= 0 {
					break
				}
				if int64(tier.ClearQuestMainAreaCount) > r.clears || slices.Contains(r.link.Received, tier.Id) {
					continue
				}
				amount += min(left, int64(tier.ResourceAmount))
				r.link.Received = append(r.link.Received, tier.Id)
			}
			if err := opuser.SaveInviteLink(ctx, r.link); err != nil {
				return nil, err
			}
		}
		if len(selected) != 0 {
			return nil, viber.FailedPreconditionf("unknown or expired guest")
		}
		updated := &papi.UpdatedData{}
		response = &papi.InviteReceiveHostRewardsResponse{CommonResponse: viber.NewCommonResponse(updated)}
		if amount > 0 {
			resource := &pmaster.RewardResource{ResourceType: setting.HostRewardResourceType, ResourceId: setting.HostRewardResourceId, Amount: int32(amount)}
			response.Results, err = viber.GrantExchangeRewards(ctx, self, resource, updated)
			if err != nil {
				return nil, err
			}
			invite.ReceivedHostRewardTotalAmount += amount
			if err := opuser.SaveUserInvite(ctx, self, invite); err != nil {
				return nil, err
			}
			updated.Invite = invite
		}
		return nil, nil
	})
	if err != nil {
		return nil, viber.GameplayError(err)
	}
	return response, nil
}
