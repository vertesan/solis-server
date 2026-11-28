package quest

import (
	"context"
	"github.com/vertesan/solis-server/internal/db/transaction"

	"github.com/vertesan/solis-server/internal/db/store/opmaster"
	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/proto/penum"
	"github.com/vertesan/solis-server/internal/server/rpc/servers/internal/viber"
)

func (s *QuestServer) ListTowerRanking(ctx context.Context, req *papi.QuestListTowerRankingRequest) (*papi.QuestListTowerRankingResponse, error) {
	return transaction.ReadSnapshot(ctx, func(ctx context.Context) (*papi.QuestListTowerRankingResponse, error) {
		if req.GetAreaId() == "" {
			return nil, viber.InvalidArgumentf("areaId is required")
		}
		area, err := opmaster.FindArea(ctx, req.GetAreaId())
		if err != nil {
			return nil, viber.GameplayError(err)
		}
		if area.GetType() != penum.AreaType_AreaType_Tower && area.GetType() != penum.AreaType_AreaType_SubTower {
			return nil, viber.InvalidArgumentf("area is not a tower")
		}
		suid := viber.GetSuid(ctx).String()
		user, err := opuser.FindUser(ctx, suid)
		if err != nil {
			return nil, err
		}
		response := &papi.QuestListTowerRankingResponse{TotalQuestNum: int32(len(area.QuestIds)), CommonResponse: viber.NewCommonResponse(nil)}
		floor, err := opuser.TowerFloor(ctx, suid, area.Id)
		if err != nil {
			return nil, err
		}
		if floor > 0 && floor <= len(area.QuestIds) {
			response.SelfQuestId = area.QuestIds[floor-1]
			response.SelfHighestRank, err = opuser.TowerBoard.Position(ctx, user.DivisionId, area.Id, suid, int64(floor), nil)
			if err != nil {
				return nil, err
			}
		}
		setting, err := opmaster.GameSetting(ctx)
		if err != nil {
			return nil, err
		}
		rows, err := opuser.TowerBoard.Leaders(ctx, user.DivisionId, area.Id, 1, int(setting.QuestRankingDisplayNum), nil)
		if err != nil {
			return nil, err
		}
		owners := map[string]string{}
		for _, r := range rows {
			if r.Score <= int64(len(area.QuestIds)) {
				owners[r.SUID] = area.QuestIds[r.Score-1]
			}
		}
		replays, err := opuser.RankReplays(ctx, owners, false)
		if err != nil {
			return nil, err
		}
		for i, r := range rows {
			id := owners[r.SUID]
			if id == "" {
				continue
			}
			row := &papi.QuestTowerRankInfo{Rank: int32(i + 1), QuestId: id, UserId: r.PublicID, UserName: r.Name, EmblemId: r.EmblemID}
			if replay := replays[r.SUID]; replay != nil {
				row.DeckName = replay.DeckName
				row.Cards = replay.Cards
			}
			response.Ranks = append(response.Ranks, row)
		}
		return response, nil

	})
}
