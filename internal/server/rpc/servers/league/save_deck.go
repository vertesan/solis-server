package league

import (
	"context"
	"errors"
	"time"

	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"github.com/vertesan/solis-server/internal/db/transaction"
	"github.com/vertesan/solis-server/internal/makino/competition"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/proto/penum"
	"github.com/vertesan/solis-server/internal/proto/ptransaction"
	"github.com/vertesan/solis-server/internal/server/rpc/servers/internal/viber"
)

func (s *LeagueServer) SaveDeck(ctx context.Context, req *papi.LeagueSaveDeckRequest) (*papi.LeagueSaveDeckResponse, error) {
	if req.GetDeckType() < 1 || req.GetDeckType() > 2 || len(req.GetDeckPositions()) > 5 {
		return nil, viber.InvalidArgumentf("a valid league deck is required")
	}
	if _, ok := penum.DeckEditType_name[int32(req.GetDeckEditType())]; !ok {
		return nil, viber.InvalidArgumentf("unknown edit type")
	}
	now := time.Now().UnixMilli()
	active := competition.League(now)
	season := active
	if req.GetSeasonId() == active.NextId {
		season = competition.League(active.EndTime + 1000)
	} else if req.GetSeasonId() != active.Id {
		return nil, viber.FailedPreconditionf("league season changed")
	}
	suid := viber.GetSuid(ctx).String()
	var response *papi.LeagueSaveDeckResponse
	err := transaction.WithTransaction(ctx, func(ctx context.Context) (any, error) {
		if err := viber.RequireFunctionUnlocked(ctx, suid, penum.FunctionLockType_FunctionLockType_League); err != nil {
			return nil, err
		}
		p, err := viber.ValidateDeckPositions(ctx, suid, req.DeckPositions)
		if err != nil {
			return nil, err
		}
		if err := opuser.LockSocialAccounts(ctx, suid); err != nil {
			return nil, err
		}
		if err := opuser.PruneLeaguePositions(ctx, suid, active.Id, active.NextId); err != nil {
			return nil, err
		}
		if err := opuser.ReplaceLeagueDeck(ctx, suid, season.Id, req.DeckType, p); err != nil {
			return nil, err
		}
		updated := &papi.UpdatedData{}
		for _, pos := range p {
			updated.LeagueDeckPositions = append(updated.LeagueDeckPositions, &ptransaction.UserLeagueDeckPosition{
				LeagueSeasonId:   season.Id,
				DeckType:         req.DeckType,
				Position:         pos.Position,
				CardId:           pos.CardId,
				Part1AccessoryId: pos.Part1AccessoryId,
				Part2AccessoryId: pos.Part2AccessoryId,
				PhotoIds:         pos.PhotoIds,
				CostumeId:        pos.CostumeId,
				HairId:           pos.HairId,
			})
		}
		response = &papi.LeagueSaveDeckResponse{DeckPositions: p, CommonResponse: viber.NewCommonResponse(updated)}
		if season.Id != active.Id {
			return nil, nil
		}
		member, err := seasonMember(ctx, suid, season)
		if errors.Is(err, errLeagueAggregating) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		decks, err := opuser.LeaguePositions(ctx, suid, season.Id)
		if err != nil {
			return nil, err
		}
		if err := summarizeLeagueDecks(ctx, member, decks); err != nil {
			return nil, err
		}
		if err := opuser.SaveLeagueSeason(ctx, member); err != nil {
			return nil, err
		}
		if err := checkin(ctx, member, now, decks); err != nil {
			return nil, err
		}
		return nil, nil
	})
	return response, viber.GameplayError(err)
}
