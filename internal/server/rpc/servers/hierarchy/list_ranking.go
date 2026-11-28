package hierarchy

import (
	"context"

	"github.com/vertesan/solis-server/internal/db/store/opmaster"
	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"github.com/vertesan/solis-server/internal/db/transaction"
	"github.com/vertesan/solis-server/internal/proto/papi"

	"github.com/vertesan/solis-server/internal/server/rpc/servers/internal/viber"
)

func (s *HierarchyServer) ListRanking(ctx context.Context, _ *papi.Empty) (*papi.HierarchyRankingResponse, error) {
	suid := viber.GetSuid(ctx).String()
	var response *papi.HierarchyRankingResponse
	err := transaction.WithTransaction(ctx, func(ctx context.Context) (any, error) {
		user, err := opuser.FindUser(ctx, suid)
		if err != nil {
			return nil, err
		}
		rows, err := opuser.HierarchyBoard.Leaders(ctx, user.DivisionId, "", 0, 100, nil)
		if err != nil {
			return nil, err
		}
		ids := make([]string, len(rows))
		for i, r := range rows {
			ids[i] = r.SUID
		}
		decks, err := opuser.RankingDecks(ctx, ids)
		if err != nil {
			return nil, err
		}
		grades, err := opmaster.FindAllHierarchyDetailGrades(ctx)
		if err != nil {
			return nil, err
		}
		response = &papi.HierarchyRankingResponse{CommonResponse: viber.NewCommonResponse(nil)}
		for i, r := range rows {
			rank := int32(i + 1)
			grade, err := viber.ResolveHierarchyDetailGrade(grades, r.Score, rank)
			if err != nil {
				return nil, err
			}
			row := &papi.HierarchyRankUserInfo{CurrentRank: rank, CurrentDetailGradeId: grade.Id, CurrentPoint: r.Score, UserId: r.PublicID, ManagerName: r.Name, ManagerLevel: r.ManagerLevel, EmblemId: r.EmblemID}
			if d := decks[r.SUID]; d != nil {
				row.DeckName = d.Name
				row.CardInfos = d.Cards
			}
			response.RankUserInfos = append(response.RankUserInfos, row)
		}
		return nil, nil
	})
	if err != nil {
		return nil, viber.GameplayError(err)
	}
	return response, nil
}
