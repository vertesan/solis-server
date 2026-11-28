package pvp

import (
	"context"
	"time"

	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"github.com/vertesan/solis-server/internal/db/transaction"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/server/rpc/servers/internal/viber"
)

func (s *PvpServer) ListRanking(ctx context.Context, req *papi.PvpListRankingRequest) (*papi.PvpListRankingResponse, error) {
	if req.GetPvpSeasonId() == "" {
		return nil, viber.InvalidArgumentf("pvpSeasonId is required")
	}
	var resp *papi.PvpListRankingResponse
	err := transaction.WithTransaction(ctx, func(ctx context.Context) (any, error) {
		self, _, err := participant(ctx, viber.GetSuid(ctx).String(), req.PvpSeasonId, time.Now().UnixMilli())
		if err != nil {
			return nil, err
		}
		rows, err := opuser.ListPvpRanking(ctx, self)
		if err != nil {
			return nil, err
		}
		rank, err := opuser.PvpRank(ctx, self)
		if err != nil {
			return nil, err
		}
		resp = &papi.PvpListRankingResponse{SelfRank: rank, SelfPoint: self.Point, CommonResponse: viber.NewCommonResponse(nil)}
		ids := make([]string, 0, len(rows))
		for _, row := range rows {
			ids = append(ids, row.SUID)
		}
		identities, err := opuser.BattleIdentities(ctx, ids)
		if err != nil {
			return nil, err
		}
		for i, r := range rows {
			current, exists := identities[r.SUID]
			if !exists {
				continue
			}
			info := &papi.LiveRankingInfo{
				UserId:       r.PublicID,
				Name:         current.Name,
				ManagerLevel: current.ManagerLevel,
				Point:        r.Point,
				Rank:         int32(i + 1),
				EmblemId:     current.Emblem,
				DeckName:     r.DeckName,
			}
			for _, c := range r.Cards {
				info.CardInfos = append(info.CardInfos, &papi.LiveCardInfo{Position: c.Position, CardId: c.CardId, Level: c.Level, Rarity: c.Rarity, EvolutionLevel: c.EvolutionLevel})
			}
			resp.RankingInfos = append(resp.RankingInfos, info)
		}
		return nil, nil
	})
	return resp, viber.GameplayError(err)
}
