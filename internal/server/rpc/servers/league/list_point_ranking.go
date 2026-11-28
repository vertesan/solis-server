package league

import (
	"context"

	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/server/rpc/servers/internal/viber"
)

func (s *LeagueServer) ListPointRanking(ctx context.Context, req *papi.LeagueListPointRankingRequest) (*papi.LeagueListPointRankingResponse, error) {
	r, err := requested(ctx, req.GetSeasonId())
	if err != nil {
		return nil, viber.GameplayError(err)
	}
	rows, err := opuser.ListLeagueRanking(ctx, r)
	if err != nil {
		return nil, err
	}
	resp := &papi.LeagueListPointRankingResponse{CommonResponse: viber.NewCommonResponse(nil)}
	ids := make([]string, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.SUID)
	}
	identities, err := opuser.BattleIdentities(ctx, ids)
	if err != nil {
		return nil, err
	}
	for i, row := range rows {
		current, ok := identities[row.SUID]
		if !ok {
			continue
		}
		resp.Rankings = append(resp.Rankings, &papi.LeaguePointRanking{
			UserId:     row.PublicID,
			Name:       current.Name,
			Point:      row.Point,
			Rank:       int32(i + 1),
			EmblemId:   current.Emblem,
			DeckACards: row.DeckA,
			DeckBCards: row.DeckB,
		})
	}
	return resp, nil
}
