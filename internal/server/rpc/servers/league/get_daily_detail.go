package league

import (
	"context"

	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/server/rpc/servers/internal/viber"
)

func (s *LeagueServer) GetDailyDetail(ctx context.Context, req *papi.LeagueGetDailyDetailRequest) (*papi.LeagueGetDailyDetailResponse, error) {
	r, err := requested(ctx, req.GetSeasonId())
	if err != nil {
		return nil, viber.GameplayError(err)
	}
	day, err := opuser.FindLeagueDay(ctx, r.Season, r.SUID, req.GetDate())
	if err != nil {
		return nil, viber.GameplayError(err)
	}
	if !day.Settled || day.Result == nil {
		return nil, viber.FailedPreconditionf("league day is not settled")
	}
	resp := &papi.LeagueGetDailyDetailResponse{
		DeckACards:     day.CardsA,
		DeckBCards:     day.CardsB,
		WinCount:       day.Result.WinCount,
		LoseCount:      day.Result.LoseCount,
		Rank:           day.Result.Rank,
		Point:          day.Result.Point,
		CommonResponse: viber.NewCommonResponse(nil),
	}
	// Resolve current profile identities in one bounded read. Deleted opponents
	// do not leave clickable or reusable public IDs in past battle listings.
	profiles, err := viber.LoadPublicProfiles(ctx, day.OpponentSUIDs)
	if err != nil {
		return nil, err
	}
	for i, b := range day.Battles {
		if i < len(day.OpponentSUIDs) && profiles[day.OpponentSUIDs[i]] != nil {
			resp.BattleResultInfos = append(resp.BattleResultInfos, b)
		}
	}
	return resp, nil
}
