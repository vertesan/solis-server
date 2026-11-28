package league

import (
	"context"

	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/server/rpc/servers/internal/viber"
)

func (s *LeagueServer) ListCardHighestScoreRanking(ctx context.Context, req *papi.LeagueListCardHighestScoreRankingRequest) (*papi.LeagueListCardHighestScoreRankingResponse, error) {
	rows, err := cardRanks(ctx, req.GetSeasonId(), "highest")
	if err != nil {
		return nil, viber.GameplayError(err)
	}
	return &papi.LeagueListCardHighestScoreRankingResponse{Rankings: rows, CommonResponse: viber.NewCommonResponse(nil)}, nil
}
