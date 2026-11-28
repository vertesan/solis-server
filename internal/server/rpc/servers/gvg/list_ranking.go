package gvg

import (
	"context"
	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"github.com/vertesan/solis-server/internal/db/transaction"
	"github.com/vertesan/solis-server/internal/makino/union"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/server/rpc/servers/internal/viber"
	"time"
)

func (*GvgServer) ListRanking(ctx context.Context, r *papi.GvgListRankingRequest) (*papi.GvgListRankingResponse, error) {
	now := time.Now()
	s := union.At(now.UnixMilli())
	suid := viber.GetSuid(ctx).String()
	var res *papi.GvgListRankingResponse
	err := transaction.WithTransaction(ctx, func(ctx context.Context) (any, error) {
		e, err := activeEncounter(ctx, suid, r.GetGvgSeasonId(), s.Match, now)
		if err != nil {
			return nil, err
		}
		rows, err := opuser.GvgLeaders(ctx, s.Number, e.user.DivisionId, e.user.GuildId, 100)
		if err != nil {
			return nil, err
		}
		res = &papi.GvgListRankingResponse{CommonResponse: viber.NewCommonResponse(nil)}
		for i, row := range rows {
			if row.Ranking == nil {
				continue
			}
			info := row.Ranking
			info.Rank = int32(i + 1)
			info.Point = row.TotalPoint
			res.RankingInfos = append(res.RankingInfos, info)
		}
		self, err := opuser.FindGvgSeason(ctx, suid, s.Number)
		if err != nil {
			return nil, err
		}
		if self != nil && self.Ranking != nil {
			res.SelfPoint = self.TotalPoint
			res.SelfRank, _, err = opuser.GvgRank(ctx, self)
		}
		return nil, err
	})
	if err != nil {
		return nil, viber.GameplayError(err)
	}
	return res, nil
}
