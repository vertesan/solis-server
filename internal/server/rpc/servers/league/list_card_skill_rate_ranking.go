package league

import (
	"context"

	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/server/rpc/servers/internal/viber"
)

func (s *LeagueServer) ListCardSkillRateRanking(ctx context.Context, req *papi.LeagueListCardSkillRateRankingRequest) (*papi.LeagueListCardSkillRateRankingResponse, error) {
	rows, err := cardRanks(ctx, req.GetSeasonId(), "rate")
	if err != nil {
		return nil, viber.GameplayError(err)
	}
	return &papi.LeagueListCardSkillRateRankingResponse{Rankings: rows, CommonResponse: viber.NewCommonResponse(nil)}, nil
}
