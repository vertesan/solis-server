package league

import (
	"context"

	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/server/rpc/servers/internal/viber"
)

func (s *LeagueServer) ListCardMvpRanking(ctx context.Context, req *papi.LeagueListCardMvpRankingRequest) (*papi.LeagueListCardMvpRankingResponse, error) {
	rows, err := cardRanks(ctx, req.GetSeasonId(), "mvp")
	if err != nil {
		return nil, viber.GameplayError(err)
	}
	return &papi.LeagueListCardMvpRankingResponse{Rankings: rows, CommonResponse: viber.NewCommonResponse(nil)}, nil
}
