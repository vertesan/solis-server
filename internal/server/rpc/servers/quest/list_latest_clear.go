package quest

import (
	"context"
	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"github.com/vertesan/solis-server/internal/db/transaction"
	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/vertesan/solis-server/internal/db/store/opmaster"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/server/rpc/servers/internal/viber"
)

func (s *QuestServer) ListLatestClear(ctx context.Context, req *papi.QuestListLatestClearRequest) (*papi.QuestListLatestClearResponse, error) {
	return transaction.ReadSnapshot(ctx, func(ctx context.Context) (*papi.QuestListLatestClearResponse, error) {
		if req.GetQuestId() == "" {
			return nil, viber.InvalidArgumentf("questId is required")
		}
		if _, err := opmaster.FindQuest(ctx, req.GetQuestId()); err != nil {
			return nil, viber.GameplayError(err)
		}
		suid := viber.GetSuid(ctx).String()
		user, err := opuser.FindUser(ctx, suid)
		if err != nil {
			return nil, err
		}
		rows, err := opuser.LatestClearBoard.Leaders(ctx, user.DivisionId, req.QuestId, 1, 3, bson.M{"SUID": bson.M{"$ne": suid}})
		if err != nil {
			return nil, err
		}
		owners := map[string]string{}
		for _, r := range rows {
			owners[r.SUID] = req.QuestId
		}
		replays, err := opuser.RankReplays(ctx, owners, false)
		if err != nil {
			return nil, err
		}
		response := &papi.QuestListLatestClearResponse{CommonResponse: viber.NewCommonResponse(nil)}
		for _, r := range rows {
			replay := replays[r.SUID]
			if replay == nil || !replay.Cleared {
				continue
			}
			response.Clears = append(response.Clears, &papi.QuestClearInfo{Score: replay.Score, UserName: r.Name, UserId: r.PublicID, EmblemId: r.EmblemID, DeckName: replay.DeckName, Cards: replay.Cards, IsLiveResultDetailAvailable: true})
		}
		return response, nil

	})
}
