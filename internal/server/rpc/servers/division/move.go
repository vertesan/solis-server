package division

import (
	"context"
	"github.com/vertesan/solis-server/internal/db/store/opsolis"
	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"github.com/vertesan/solis-server/internal/db/transaction"
	"github.com/vertesan/solis-server/internal/makino/union"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/server/rpc/servers/internal/viber"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"time"
)

func (s *DivisionServer) Move(ctx context.Context, req *papi.DivisionMoveRequest) (*papi.DivisionMoveResponse, error) {
	if req.GetDivisionId() == "" {
		return nil, viber.InvalidArgumentf("divisionId is required")
	}
	suid := viber.GetSuid(ctx).String()
	var response *papi.DivisionMoveResponse
	err := transaction.WithTransaction(ctx, func(ctx context.Context) (any, error) {
		u, err := opuser.LockUserQuestStart(ctx, suid)
		if err != nil {
			return nil, err
		}
		divisions, err := opsolis.FindAllDivisions(ctx)
		if err != nil {
			return nil, err
		}
		if err := opuser.DivisionAverageLevels(ctx, divisions); err != nil {
			return nil, err
		}
		var first, target *papi.DivisionInfo
		for _, d := range divisions {
			if d.Id == u.FirstDivisionId {
				first = d
			}
			if d.Id == req.DivisionId {
				target = d
			}
		}
		if target == nil {
			return nil, status.Error(codes.NotFound, "unknown division")
		}
		if target.Id == u.DivisionId {
			return nil, viber.FailedPreconditionf("already in this division")
		}
		if first == nil || target.LevelAvg < first.LevelAvg {
			return nil, viber.FailedPreconditionf("destination group average level is below the initial group")
		}
		old := u.DivisionId
		now := time.Now().UnixMilli()
		u.DivisionId, u.DivisionMovedTime = target.Id, now
		if err := opuser.UpsertUser(ctx, suid, u); err != nil {
			return nil, err
		}
		if err := opuser.MoveRankings(ctx, suid, target.Id, now); err != nil {
			return nil, err
		}
		if err := opuser.ResetDivisionBattle(ctx, suid, old); err != nil {
			return nil, err
		}
		if err := opuser.ResetDivisionGvg(ctx, suid, old, target.Id, union.At(now).Number); err != nil {
			return nil, err
		}
		response = &papi.DivisionMoveResponse{CommonResponse: viber.NewCommonResponse(&papi.UpdatedData{User: u})}
		return nil, nil
	})
	if err != nil {
		return nil, viber.GameplayError(err)
	}
	return response, nil
}
