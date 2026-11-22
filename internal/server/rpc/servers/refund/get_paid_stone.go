package refund

import (
	"context"
	"strconv"

	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/server/rpc/servers/internal/viber"
)

func (s *RefundServer) GetPaidStone(ctx context.Context, _ *papi.Empty) (*papi.RefundGetPaidStoneResponse, error) {
	balance, err := opuser.FindUserBalance(ctx, viber.GetSuid(ctx).String())
	if err != nil {
		return nil, viber.GameplayError(err)
	}
	return &papi.RefundGetPaidStoneResponse{
		TotalPaidStone: strconv.FormatInt(int64(balance.GetPaidBalance()), 10),
		// Solis has no real-money refund request page.
		RefundRequestUrl: "",
	}, nil
}
