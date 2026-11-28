package league

import (
	"context"
	"errors"
	"time"

	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"github.com/vertesan/solis-server/internal/makino/competition"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/server/rpc/servers/internal/viber"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

func (s *LeagueServer) GetLastSeasonResult(ctx context.Context, _ *papi.Empty) (*papi.LeagueGetLastSeasonResultResponse, error) {
	season := competition.League(time.Now().UnixMilli() - 7*competition.DayMillis)
	r, err := requested(ctx, season.Id)
	resp := &papi.LeagueGetLastSeasonResultResponse{SeasonName: season.Name, CommonResponse: viber.NewCommonResponse(nil)}
	if errors.Is(err, mongo.ErrNoDocuments) {
		return resp, nil
	}
	if err != nil {
		return nil, viber.GameplayError(err)
	}
	resp.SeasonResultInfo, err = viber.FinalLeagueResult(ctx, r, time.Now().UnixMilli())
	if err != nil {
		return nil, err
	}
	if resp.SeasonResultInfo == nil {
		return resp, nil
	}
	resp.SeasonCardResultInfos, err = cardResults(ctx, r)
	if err != nil {
		return nil, err
	}
	days, err := opuser.ListLeagueDays(ctx, season.Id, r.SUID)
	if err != nil {
		return nil, err
	}
	for _, d := range days {
		if d.Settled && d.Result != nil {
			resp.DailyResultInfos = append(resp.DailyResultInfos, d.Result)
		}
	}
	resp.SkillActivationRateValidJoinCount = 1
	resp.RankExistInfo = &papi.LeagueRankExistInfo{IsPointExist: true}
	return resp, nil
}
