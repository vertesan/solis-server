package quest

import (
	"context"
	"github.com/vertesan/solis-server/internal/db/transaction"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/server/rpc/servers/internal/viber"
)

func (s *QuestServer) Top(ctx context.Context, _ *papi.Empty) (*papi.QuestTopResponse, error) {
	suid := viber.GetSuid(ctx).String()
	var response *papi.QuestTopResponse
	err := transaction.WithTransaction(ctx, func(ctx context.Context) (any, error) {
		updated := &papi.UpdatedData{}

		gvgInfo, err := viber.CurrentGvgInfo(ctx, suid, questNow())
		if err != nil {
			return nil, err
		}

		catalog, err := loadQuestCatalog(ctx, suid, questNow(), updated)
		if err != nil {
			return nil, err
		}
		bulk, err := loadQuestBulkDailyEntries(ctx, suid, catalog)
		if err != nil {
			return nil, err
		}
		hierarchy, state, changed, err := viber.ReconcileHierarchyNotification(ctx, suid, 0)
		if err != nil {
			return nil, err
		}
		if changed {
			updated.Hierarchy = state
		}
		pvpInfo, err := viber.CurrentPvpInfo(ctx, suid, questNow())
		if err != nil {
			return nil, err
		}
		response = &papi.QuestTopResponse{
			GvgInfo:        gvgInfo,
			MainAreaGroups: catalog.Main, DailyAreas: catalog.Daily, TowerArea: catalog.Tower.GetArea(), ContestArea: catalog.Contest,
			CurrentTowerQuestId: catalog.Tower.GetCurrentTowerQuestId(), IsDailyPlayable: catalog.DailyPlayable,
			ContestTotalScore: catalog.ContestScore, HasUnplayedContest: catalog.HasUnplayed, IsTowerTopUnlocked: catalog.TowerUnlocked,
			PvpInfo: pvpInfo, HierarchyNotiInfo: hierarchy, BulkDailyInfos: questBulkDailyInfos(bulk), CommonResponse: viber.NewCommonResponse(updated),
		}
		return nil, nil
	})
	return response, viber.GameplayError(err)
}
