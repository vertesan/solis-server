package pvp

import (
	"context"
	"time"

	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"github.com/vertesan/solis-server/internal/db/transaction"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/server/rpc/servers/internal/viber"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func (s *PvpServer) Top(ctx context.Context, _ *papi.Empty) (*papi.PvpTopResponse, error) {
	suid := viber.GetSuid(ctx).String()
	now := time.Now().UnixMilli()
	var resp *papi.PvpTopResponse
	err := transaction.WithTransaction(ctx, func(ctx context.Context) (any, error) {
		row, battle, err := participant(ctx, suid, "", now)
		if status.Code(err) == codes.NotFound {
			resp = &papi.PvpTopResponse{CommonResponse: viber.NewCommonResponse(nil)}
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		rank, err := opuser.PvpRank(ctx, row)
		if err != nil {
			return nil, err
		}
		opps, err := opponents(ctx, row)
		if err != nil {
			return nil, err
		}
		resp = &papi.PvpTopResponse{
			TopResult: &papi.PvpTopResultInfo{
				PvpSeason:                battle.Season,
				PvpQuest:                 battle.Quest,
				PvpRewards:               battle.Rewards,
				Rank:                     int64(rank),
				PvpTicketAvailableAmount: 3 - row.Tickets,
				UserPvpSeason:            &papi.UserPvpSeasonInfo{Point: row.Point, ChallengeCount: battle.Season.ChallengeCount - row.Used},
			},
			OpponentInfos:  opps,
			CommonResponse: viber.NewCommonResponse(nil),
		}
		return nil, nil
	})
	return resp, viber.GameplayError(err)
}
