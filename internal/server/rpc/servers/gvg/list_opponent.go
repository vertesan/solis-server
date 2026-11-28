package gvg

import (
	"context"
	"github.com/vertesan/solis-server/internal/db/transaction"
	"github.com/vertesan/solis-server/internal/makino/union"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/server/rpc/servers/internal/viber"
	"time"
)

func (*GvgServer) ListOpponent(ctx context.Context, r *papi.GvgListOpponentRequest) (*papi.GvgListOpponentResponse, error) {
	now := time.Now()
	suid := viber.GetSuid(ctx).String()
	var res *papi.GvgListOpponentResponse
	err := transaction.WithTransaction(ctx, func(ctx context.Context) (any, error) {
		e, err := activeEncounter(ctx, suid, r.GetGvgSeasonId(), union.At(now.UnixMilli()).Match, now)
		if err != nil {
			return nil, err
		}
		rows, err := e.opponents(ctx)
		if err != nil {
			return nil, err
		}
		res = &papi.GvgListOpponentResponse{CommonResponse: viber.NewCommonResponse(nil)}
		for _, row := range rows {
			res.OpponentInfos = append(res.OpponentInfos, row.info)
		}
		return nil, nil
	})
	if err != nil {
		return nil, viber.GameplayError(err)
	}
	return res, nil
}
