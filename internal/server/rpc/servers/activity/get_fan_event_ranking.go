package activity

import (
	"context"
	"errors"
	"github.com/vertesan/solis-server/internal/db/store/opmaster"
	"github.com/vertesan/solis-server/internal/db/transaction"

	"github.com/vertesan/solis-server/internal/db/model/user/umodel"
	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/server/rpc/servers/internal/viber"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func (s *ActivityServer) GetFanEventRanking(ctx context.Context, req *papi.ActivityGetFanEventRankingRequest) (*papi.ActivityGetFanEventRankingResponse, error) {
	return transaction.ReadSnapshot(ctx, func(ctx context.Context) (*papi.ActivityGetFanEventRankingResponse, error) {
		if req.GetActivityFanEventId() == "" {
			return nil, status.Error(codes.InvalidArgument, "activityFanEventId is required")
		}
		suid := viber.GetSuid(ctx).String()
		info, err := opuser.FindUserFanEventInfo(ctx, suid)
		if err != nil {
			return nil, err
		}
		if findUserFanEvent(info, req.GetActivityFanEventId()) == nil {
			return nil, status.Error(codes.NotFound, "fan event not found")
		}
		ranking, err := opuser.FindUserFanEventRanking(ctx, suid, req.GetActivityFanEventId())
		if err != nil {
			if !errors.Is(err, mongo.ErrNoDocuments) {
				return nil, err
			}
			ranking = &umodel.UserFanEventRanking{SUID: suid, ActivityFanEventId: req.GetActivityFanEventId(), CharacterIds: []string{}}
		}
		user, err := opuser.FindUser(ctx, suid)
		if err != nil {
			return nil, err
		}
		response := &papi.ActivityGetFanEventRankingResponse{SelfScore: ranking.BestScore, CommonResponse: viber.NewCommonResponse(nil)}
		if ranking.BestScore > 0 {
			rank, err := opuser.FanEventBoard.Position(ctx, user.DivisionId, req.ActivityFanEventId, suid, ranking.BestScore, nil)
			if err != nil {
				return nil, err
			}
			response.SelfRank = int64(rank)
		}
		setting, err := opmaster.GameSetting(ctx)
		if err != nil {
			return nil, err
		}
		rows, err := opuser.FanEventBoard.Leaders(ctx, user.DivisionId, req.ActivityFanEventId, 1, int(setting.ActivityFanEventRankingDisplayNum), nil)
		if err != nil {
			return nil, err
		}
		for i, r := range rows {
			response.RankInfos = append(response.RankInfos, &papi.FanEventRankingInfo{Rank: int64(i + 1), Score: r.Score, UserId: r.PublicID, Name: r.Name, ManagerLevel: r.ManagerLevel, EmblemId: r.EmblemID, CharacterIds: r.CharacterIDs})
		}
		return response, nil

	})
}
