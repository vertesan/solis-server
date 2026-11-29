package pvp

import (
	"context"
	"time"

	"github.com/vertesan/solis-server/internal/db/transaction"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/server/rpc/servers/internal/viber"
)

func (s *PvpServer) ListAsset(ctx context.Context, req *papi.PvpListAssetRequest) (*papi.PvpListAssetResponse, error) {
	var resp *papi.PvpListAssetResponse
	err := transaction.WithTransaction(ctx, func(ctx context.Context) (any, error) {
		m, err := match(ctx, req.GetPvpSeasonId(), req.GetOpponentId(), req.GetDeckNumber(), time.Now().UnixMilli())
		if err != nil {
			return nil, err
		}
		a, err := viber.BattleFormationAssets(ctx, m.self.SUID, m.own)
		if err != nil {
			return nil, err
		}
		var b []*papi.LiveCharacterAssetInfo
		if m.rival.player == nil {
			b, err = viber.TrainingBattleAssets(ctx, m.rival.info)
		} else {
			b, err = viber.BattleFormationAssets(ctx, m.rival.player.SUID, m.other)
		}
		if err != nil {
			return nil, err
		}
		resp = &papi.PvpListAssetResponse{CharacterAssets: a, OpponentCharacterAssets: b, CommonResponse: viber.NewCommonResponse(nil)}
		return nil, nil
	})
	return resp, viber.GameplayError(err)
}
