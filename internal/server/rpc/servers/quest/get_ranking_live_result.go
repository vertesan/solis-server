package quest

import (
	"context"
	"errors"
	"github.com/vertesan/solis-server/internal/db/store/opmaster"
	"github.com/vertesan/solis-server/internal/db/transaction"
	"github.com/vertesan/solis-server/internal/proto/penum"

	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/server/rpc/servers/internal/viber"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func (s *QuestServer) GetRankingLiveResult(ctx context.Context, req *papi.QuestGetRankingLiveResultRequest) (*papi.QuestGetRankingLiveResultResponse, error) {
	return transaction.ReadSnapshot(ctx, func(ctx context.Context) (*papi.QuestGetRankingLiveResultResponse, error) {
		if req.GetQuestId() == "" || req.GetUserId() == "" {
			return nil, viber.InvalidArgumentf("questId and userId are required")
		}
		suid := viber.GetSuid(ctx).String()
		target, err := opuser.FindSocialPublic(ctx, req.UserId)
		if err != nil {
			return nil, viber.GameplayError(err)
		}
		if target.ServerUserId != suid {
			self, err := opuser.FindUser(ctx, suid)
			if err != nil {
				return nil, err
			}
			peer, err := opuser.FindUser(ctx, target.ServerUserId)
			if err != nil {
				return nil, viber.GameplayError(err)
			}
			master, err := opmaster.FindQuest(ctx, req.QuestId)
			if err != nil {
				return nil, viber.GameplayError(err)
			}
			area, err := opmaster.FindArea(ctx, master.AreaId)
			if err != nil {
				return nil, viber.GameplayError(err)
			}
			if area.Type != penum.AreaType_AreaType_Contest {
				return nil, status.Error(codes.NotFound, "no public contest replay")
			}
			quest, err := opuser.FindUserQuest(ctx, target.ServerUserId, req.QuestId)
			if err != nil {
				return nil, viber.GameplayError(err)
			}
			replay, err := opuser.FindQuestLiveReplayInfo(ctx, target.ServerUserId, req.QuestId, opuser.QuestLiveReplayBest)
			if err != nil {
				return nil, viber.GameplayError(err)
			}
			setting, err := opmaster.GameSetting(ctx)
			if err != nil {
				return nil, err
			}
			rank, err := opuser.ContestBoard.Position(ctx, self.DivisionId, req.QuestId, target.ServerUserId, quest.HighestScore, nil)
			if err != nil {
				return nil, err
			}
			if self.DivisionId != peer.DivisionId || rank > setting.QuestRankingLiveReplayableNum || quest.HighestScore <= 0 || replay.Score != quest.HighestScore {
				return nil, status.Error(codes.NotFound, "live result is not available")
			}
		}
		suid = target.ServerUserId
		replay, err := opuser.FindQuestLiveResult(ctx, suid, req.GetQuestId(), opuser.QuestLiveReplayBest)
		if errors.Is(err, mongo.ErrNoDocuments) {
			return nil, status.Error(codes.NotFound, "live result is not available")
		}
		if err != nil {
			return nil, viber.GameplayError(err)
		}
		patterns, err := questReplayRankPatterns(ctx, req.GetQuestId(), replay.GetRankPatterns())
		if err != nil {
			return nil, viber.GameplayError(err)
		}
		return &papi.QuestGetRankingLiveResultResponse{
			Result: replay.GetResult(), RankPatterns: patterns, CommonResponse: viber.NewCommonResponse(nil),
		}, nil

	})
}
