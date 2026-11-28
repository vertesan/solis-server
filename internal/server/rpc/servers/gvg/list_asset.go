package gvg

import (
	"context"
	"github.com/vertesan/solis-server/internal/db/transaction"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/server/rpc/servers/internal/viber"
	"time"
)

func (*GvgServer) ListAsset(ctx context.Context, r *papi.GvgListAssetRequest) (*papi.GvgListAssetResponse, error) {
	if r.GetOpponentId() == "" || r.GetDeckNumber() <= 0 {
		return nil, viber.InvalidArgumentf("opponent and deck are required")
	}
	suid := viber.GetSuid(ctx).String()
	var res *papi.GvgListAssetResponse
	now := time.Now()
	err := transaction.WithTransaction(ctx, func(ctx context.Context) (any, error) {
		e, err := activeEncounter(ctx, suid, r.GetGvgSeasonId(), r.GetMatchNumber(), now)
		if err != nil {
			return nil, err
		}
		other, err := e.findOpponent(ctx, r.OpponentId)
		if err != nil {
			return nil, err
		}
		f, err := viber.LoadLiveFormation(ctx, suid, r.DeckNumber)
		if err != nil {
			return nil, err
		}
		a, err := viber.BattleFormationAssets(ctx, suid, f)
		if err != nil {
			return nil, err
		}
		b, err := viber.BattleFormationAssets(ctx, other.suid, other.formation)
		if err != nil {
			return nil, err
		}
		res = &papi.GvgListAssetResponse{CharacterAssets: a, OpponentCharacterAssets: b, CommonResponse: viber.NewCommonResponse(nil)}
		return nil, nil
	})
	if err != nil {
		return nil, viber.GameplayError(err)
	}
	return res, nil
}
