package league

import (
	"context"

	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/server/rpc/servers/internal/viber"
)

func (s *LeagueServer) GetLiveResult(ctx context.Context, req *papi.LeagueGetLiveResultRequest) (*papi.LeagueGetLiveResultResponse, error) {
	if req.GetDeckType() < 1 || req.GetDeckType() > 2 || req.GetUserId() == "" {
		return nil, viber.InvalidArgumentf("a battle deck and opponent are required")
	}
	r, err := requested(ctx, req.GetSeasonId())
	if err != nil {
		return nil, viber.GameplayError(err)
	}
	other, err := opuser.GetUserAuthByPublicId(ctx, req.UserId)
	if err != nil {
		return nil, viber.GameplayError(err)
	}
	result, err := opuser.GetLeagueReplay(ctx, opuser.LeagueDayID(r.Season, r.SUID, req.Date), other.ServerUserId, req.DeckType)
	if err != nil {
		return nil, viber.GameplayError(err)
	}
	return &papi.LeagueGetLiveResultResponse{Result: result, CommonResponse: viber.NewCommonResponse(nil)}, nil
}
