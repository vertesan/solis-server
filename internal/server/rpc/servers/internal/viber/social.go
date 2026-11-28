package viber

import (
	"context"
	"github.com/vertesan/solis-server/internal/db/store/opmaster"
	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/proto/penum"
	"github.com/vertesan/solis-server/internal/proto/ptransaction"
	"time"
)

func JSTDayNumber(now time.Time) int64 { return (now.Unix() + 9*3600) / 86400 }
func ShowcaseWallet(ctx context.Context, suid string, now time.Time) (*ptransaction.UserShowcaseLike, error) {
	setting, err := opmaster.FindDefaultShowcaseSetting(ctx)
	if err != nil {
		return nil, err
	}
	return opuser.RecoverShowcaseHearts(ctx, suid, JSTDayNumber(now), int64(setting.RewardLikeObtainLimit), int64(setting.RewardLikeDailyRecovery))
}
func CollectSocialLoginRewards(ctx context.Context, suid string, response *papi.HomeEnterResponse, now time.Time) error {
	totals, err := opuser.CollectSocialRewards(ctx, suid, JSTDayNumber(now))
	if err != nil {
		return err
	}
	// Official help caps the recipient payout at ten medals per collection.
	likeMedals := min(totals.Likes, int64(10))
	amount := likeMedals + totals.Rentals
	if amount == 0 {
		return nil
	}
	const medal = "item-medal-friend"
	if _, err = GrantExchangeItem(ctx, suid, medal, amount, response.CommonResponse.UpdatedData); err != nil {
		return err
	}
	rewards := func(n int64) []*ptransaction.Reward {
		return []*ptransaction.Reward{{ResourceId: medal, ResourceType: penum.ResourceType_ResourceType_Item, Amount: n}}
	}
	if totals.Likes > 0 {
		response.ShowcaseLikedRewardResultInfo = &papi.ShowcaseLikedRewardResultInfo{LikedCount: totals.Likes, Rewards: rewards(likeMedals)}
	}
	if totals.Rentals > 0 {
		response.BuddyUsedRewardResultInfo = &papi.BuddyUsedRewardResultInfo{UsedCount: totals.Rentals, Rewards: rewards(totals.Rentals)}
	}
	return nil
}
