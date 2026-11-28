package showcase

import (
	"context"
	"errors"
	"github.com/vertesan/solis-server/internal/db/store/opmaster"
	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"github.com/vertesan/solis-server/internal/db/transaction"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/proto/penum"
	"github.com/vertesan/solis-server/internal/proto/ptransaction"
	"github.com/vertesan/solis-server/internal/server/rpc/servers/internal/viber"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"time"
)

func (s *ShowcaseServer) Like(ctx context.Context, req *papi.ShowcaseLikeRequest) (*papi.ShowcaseLikeResponse, error) {
	if req.GetUserId() == "" || req.GetNumber() <= 0 {
		return nil, viber.InvalidArgumentf("userId and number are required")
	}
	viewer := viber.GetSuid(ctx).String()
	now := time.Now().In(viber.JstLocation)
	var response *papi.ShowcaseLikeResponse
	err := transaction.WithTransaction(ctx, func(ctx context.Context) (any, error) {
		updated := &papi.UpdatedData{}
		response = &papi.ShowcaseLikeResponse{IsAlreadyLike: true, CommonResponse: viber.NewCommonResponse(updated)}
		owner, err := publicShowcaseOwner(ctx, req.UserId)
		if err != nil || owner == "" || owner == viewer {
			return nil, err
		}
		if err := opuser.LockSocialAccounts(ctx, viewer, owner); err != nil {
			return nil, err
		}
		c, err := opuser.FindUserShowcase(ctx, owner, req.Number)
		if errors.Is(err, mongo.ErrNoDocuments) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		if !c.IsOpen || c.ThumbnailAssetId == "" {
			return nil, nil
		}
		month := showcaseMonth(now)
		added, err := opuser.RecordShowcaseVote(ctx, &opuser.ShowcaseVote{From: viewer, To: owner, Number: req.Number, Month: month, Expires: time.Date(now.Year(), now.Month()+1, 1, 0, 0, 0, 0, viber.JstLocation)})
		if err != nil || !added {
			return nil, err
		}
		settings, err := opmaster.FindDefaultShowcaseSetting(ctx)
		if err != nil {
			return nil, err
		}
		wallet, err := opuser.RecoverShowcaseHearts(ctx, viewer, viber.JSTDayNumber(now), int64(settings.RewardLikeObtainLimit), int64(settings.RewardLikeDailyRecovery))
		if err != nil {
			return nil, err
		}
		if wallet.DailyLikeCount >= int64(settings.LikeCountLimit) {
			return nil, viber.FailedPreconditionf("daily like limit reached")
		}
		wallet.DailyLikeCount++
		if wallet.RewardLikeCount > 0 {
			resources, err := viber.ResolveRewardResources(ctx, settings.RewardLikeUsedRewardId, 1)
			if err != nil {
				return nil, err
			}
			for _, r := range resources {
				if _, err := viber.GrantExchangeRewards(ctx, viewer, r, updated); err != nil {
					return nil, err
				}
				response.Rewards = append(response.Rewards, &ptransaction.Reward{ResourceType: r.ResourceType, ResourceId: r.ResourceId, Amount: int64(r.Amount)})
			}
			wallet.RewardLikeCount--
		}
		if err := opuser.UpsertUserShowcaseLike(ctx, viewer, wallet); err != nil {
			return nil, err
		}
		updated.ShowcaseLike = wallet
		updated.TotalCount, err = opuser.FindUserTotalCount(ctx, viewer)
		if err != nil {
			return nil, err
		}
		if err := opuser.AddSocialReward(ctx, owner, viber.JSTDayNumber(now), opuser.DailySocialRewards{Likes: 1}); err != nil {
			return nil, err
		}
		updated.Missions, err = viber.AdvanceUserMissions(ctx, viewer, penum.MissionType_MissionType_ShowcaseLikeTotalCount, 1)
		if err != nil {
			return nil, err
		}
		if _, err = viber.AdvanceUserMissions(ctx, owner, penum.MissionType_MissionType_ShowcaseLikedTotalCount, 1); err != nil {
			return nil, err
		}
		response.IsAlreadyLike = false
		return nil, nil
	})
	if err != nil {
		return nil, viber.GameplayError(err)
	}
	return response, nil
}
