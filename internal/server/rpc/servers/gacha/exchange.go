package gacha

import (
	"context"
	"errors"
	"math"
	"slices"
	"time"

	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"github.com/vertesan/solis-server/internal/db/transaction"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/proto/penum"
	"github.com/vertesan/solis-server/internal/proto/ptransaction"
	"github.com/vertesan/solis-server/internal/server/rpc/servers/internal/viber"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func (s *GachaServer) Exchange(ctx context.Context, req *papi.GachaExchangeRequest) (*papi.GachaExchangeResponse, error) {
	if req.GetGachaExchangeId() == "" || req.GetCount() <= 0 {
		return nil, viber.InvalidArgumentf("gachaExchangeId and a positive count are required")
	}
	suid := viber.GetSuid(ctx).String()
	var response *papi.GachaExchangeResponse
	err := transaction.WithTransaction(ctx, func(ctx context.Context) (any, error) {
		catalog, err := viber.LoadGachaMasterCatalog(ctx)
		if err != nil {
			return nil, err
		}
		offer := catalog.Exchanges[req.GachaExchangeId]
		if offer == nil {
			return nil, status.Error(codes.NotFound, "gacha exchange not found")
		}
		banner := catalog.Gachas[offer.GachaId]
		if banner == nil || banner.ExchangeResourceType != penum.ResourceType_ResourceType_Item || banner.ExchangeResourceId == "" {
			return nil, viber.FailedPreconditionf("gacha exchange currency is unavailable")
		}
		now := time.Now().UnixMilli()
		state, err := currentGachaInfo(ctx, suid, catalog, banner, now)
		if err != nil {
			return nil, err
		}
		if !state.Unlocked {
			return nil, status.Error(codes.PermissionDenied, "gacha is locked")
		}
		if !viber.GachaExchangeAvailable(banner, offer, state.SelectedCardIds) {
			return nil, viber.FailedPreconditionf("select this card as a pickup before exchanging")
		}
		index := slices.IndexFunc(state.Exchanges, func(info *papi.GachaExchangeInfo) bool { return info.Id == offer.Id })
		if index < 0 {
			return nil, viber.FailedPreconditionf("exchange is not offered by this gacha")
		}
		exchange := state.Exchanges[index]
		nextCount := int64(exchange.ExchangedCount) + int64(req.Count)
		if exchange.ExchangedCount < 0 || nextCount > math.MaxInt32 || (offer.ExchangeLimit > 0 && nextCount > int64(offer.ExchangeLimit)) {
			return nil, viber.FailedPreconditionf("gacha exchange limit exceeded")
		}
		if offer.RequiredResourceAmount <= 0 || offer.RequiredResourceAmount > math.MaxInt64/int64(req.Count) {
			return nil, viber.FailedPreconditionf("invalid gacha exchange price")
		}
		rewards, err := resolveGachaMasterReward(ctx, offer.RewardId)
		if err != nil {
			return nil, err
		}
		if len(rewards) != 1 || rewards[0].GetResourceType() != penum.ResourceType_ResourceType_Card || rewards[0].GetAmount() != 1 {
			return nil, viber.FailedPreconditionf("gacha exchange must award one card per exchange")
		}
		updated := &papi.UpdatedData{}
		spent, err := viber.ConsumeExchangeItemStacks(ctx, suid, banner.ExchangeResourceId, offer.RequiredResourceAmount*int64(req.Count), updated)
		if err != nil {
			return nil, err
		}
		batch := newGachaOverflowGiftBatch(now)
		var results []*ptransaction.RewardResult
		for range req.Count {
			granted, err := viber.GrantGachaReward(ctx, suid, rewards[0], batch, updated)
			if err != nil {
				return nil, err
			}
			results = append(results, granted...)
		}
		if err := flushGachaOverflowGifts(ctx, batch, suid, updated); err != nil {
			return nil, err
		}
		results, err = aggregateGachaRewardResults(results)
		if err != nil {
			return nil, err
		}
		exchange.ExchangedCount, exchange.ExchangedTime = int32(nextCount), now
		if err := opuser.UpsertUserGachaInfo(ctx, suid, state); err != nil {
			return nil, err
		}
		canonicalizeGachaUpdatedData(updated)
		response = &papi.GachaExchangeResponse{
			Exchange: exchange, RewardResults: results, ConsumptionResults: spent, CommonResponse: viber.NewCommonResponse(updated),
		}
		return nil, nil
	})
	if errors.Is(err, viber.ErrExchangeInsufficientResource) {
		return nil, status.Error(codes.ResourceExhausted, "insufficient gacha points")
	}
	if err != nil {
		return nil, viber.GameplayError(err)
	}
	return response, nil
}
