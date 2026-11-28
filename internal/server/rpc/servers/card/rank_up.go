package card

import (
	"context"

	"github.com/vertesan/solis-server/internal/db/store/opmaster"
	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"github.com/vertesan/solis-server/internal/db/transaction"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/proto/penum"
	"github.com/vertesan/solis-server/internal/proto/ptransaction"
	"github.com/vertesan/solis-server/internal/server/rpc/servers/internal/viber"
)

func (s *CardServer) RankUp(ctx context.Context, req *papi.CardRankUpRequest) (*papi.CardRankUpResponse, error) {
	if req.GetCardId() == "" || req.GetRank() <= 0 {
		return nil, viber.InvalidArgumentf("cardId and a positive rank are required")
	}
	suid := viber.GetSuid(ctx).String()
	var response *papi.CardRankUpResponse
	err := transaction.WithTransaction(ctx, func(ctx context.Context) (any, error) {
		if err := viber.RequireFunctionUnlocked(ctx, suid, penum.FunctionLockType_FunctionLockType_CardRankUp); err != nil {
			return nil, err
		}
		card, err := opuser.FindUserCard(ctx, suid, req.CardId)
		if err != nil {
			return nil, err
		}
		if card.Supported {
			return nil, viber.FailedPreconditionf("remove card support before ranking up")
		}
		if card.Rank != req.Rank-1 {
			return nil, viber.FailedPreconditionf("target must be the next card rank")
		}
		rank, err := opmaster.FindCardRank(ctx, req.Rank)
		if err != nil {
			return nil, err
		}
		cost := int64(rank.RequiredExp) - int64(card.RankTotalExp)
		if !rank.IsDataExist || cost <= 0 {
			return nil, viber.FailedPreconditionf("target rank is unavailable")
		}
		item, err := viber.ConsumePermanentItem(ctx, suid, cardRankItemID, cost)
		if err != nil {
			return nil, err
		}
		card.Rank, card.RankTotalExp = rank.Rank, rank.RequiredExp
		if err := opuser.UpsertUserCard(ctx, suid, card); err != nil {
			return nil, err
		}
		response = &papi.CardRankUpResponse{CommonResponse: viber.NewCommonResponse(&papi.UpdatedData{
			Cards: []*ptransaction.UserCard{card}, Items: []*ptransaction.UserItem{item},
		})}
		return nil, nil
	})
	if err != nil {
		return nil, viber.GameplayError(err)
	}
	return response, nil
}
