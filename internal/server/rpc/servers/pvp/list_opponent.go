package pvp

import (
	"context"
	"time"

	"github.com/vertesan/solis-server/internal/db/transaction"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/server/rpc/servers/internal/viber"
)

func (s *PvpServer) ListOpponent(ctx context.Context, req *papi.PvpListOpponentRequest) (*papi.PvpListOpponentResponse, error) {
	if req.GetPvpSeasonId() == "" {
		return nil, viber.InvalidArgumentf("pvpSeasonId is required")
	}
	var resp *papi.PvpListOpponentResponse
	err := transaction.WithTransaction(ctx, func(ctx context.Context) (any, error) {
		self, _, err := participant(ctx, viber.GetSuid(ctx).String(), req.PvpSeasonId, time.Now().UnixMilli())
		if err != nil {
			return nil, err
		}
		opps, err := opponents(ctx, self)
		if err != nil {
			return nil, err
		}
		resp = &papi.PvpListOpponentResponse{OpponentInfos: opps, CommonResponse: viber.NewCommonResponse(nil)}
		return nil, nil
	})
	return resp, viber.GameplayError(err)
}
