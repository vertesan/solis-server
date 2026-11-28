package quest

import (
	"context"
	"errors"
	"github.com/vertesan/solis-server/internal/db/transaction"

	"github.com/vertesan/solis-server/internal/db/store/opmaster"
	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/proto/penum"
	"github.com/vertesan/solis-server/internal/server/rpc/servers/internal/viber"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

func (s *QuestServer) ListContestRanking(ctx context.Context, req *papi.QuestListContestRankingRequest) (*papi.QuestListContestRankingResponse, error) {
	return transaction.ReadSnapshot(ctx, func(ctx context.Context) (*papi.QuestListContestRankingResponse, error) {
		if req.GetQuestId() == "" {
			return nil, viber.InvalidArgumentf("questId is required")
		}
		master, err := opmaster.FindQuest(ctx, req.GetQuestId())
		if err != nil {
			return nil, viber.GameplayError(err)
		}
		area, err := opmaster.FindArea(ctx, master.GetAreaId())
		if err != nil {
			return nil, viber.GameplayError(err)
		}
		if area.GetType() != penum.AreaType_AreaType_Contest {
			return nil, viber.InvalidArgumentf("quest is not a contest")
		}
		suid := viber.GetSuid(ctx).String()
		quest, err := opuser.FindUserQuest(ctx, suid, master.GetId())
		if err != nil && !errors.Is(err, mongo.ErrNoDocuments) {
			return nil, err
		}
		score := quest.GetHighestScore()
		user, err := opuser.FindUser(ctx, suid)
		if err != nil {
			return nil, err
		}
		response := &papi.QuestListContestRankingResponse{SelfScore: score, CommonResponse: viber.NewCommonResponse(nil)}
		if score > 0 {
			response.SelfHighestRank, err = opuser.ContestBoard.Position(ctx, user.DivisionId, master.Id, suid, score, nil)
			if err != nil {
				return nil, err
			}
		}
		setting, err := opmaster.GameSetting(ctx)
		if err != nil {
			return nil, err
		}
		rows, err := opuser.ContestBoard.Leaders(ctx, user.DivisionId, master.Id, 1, int(setting.QuestRankingDisplayNum), nil)
		if err != nil {
			return nil, err
		}
		owners := make(map[string]string, len(rows))
		for _, r := range rows {
			owners[r.SUID] = master.Id
		}
		replays, err := opuser.RankReplays(ctx, owners, true)
		if err != nil {
			return nil, err
		}
		for i, r := range rows {
			row := &papi.QuestContestRankInfo{Rank: int32(i + 1), Score: r.Score, UserId: r.PublicID, UserName: r.Name, EmblemId: r.EmblemID}
			if replay := replays[r.SUID]; replay != nil && replay.Score == r.Score {
				row.Cards = replay.Cards
				row.DeckName = replay.DeckName
				row.IsLiveResultDetailAvailable = int32(i) < setting.QuestRankingLiveReplayableNum
			}
			response.Ranks = append(response.Ranks, row)
		}
		return response, nil

	})
}
