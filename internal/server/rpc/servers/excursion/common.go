package excursion

import (
	"context"
	"errors"

	"github.com/vertesan/solis-server/internal/db/model/user/umodel"
	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"github.com/vertesan/solis-server/internal/proto/penum"
	"github.com/vertesan/solis-server/internal/server/rpc/servers/internal/viber"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

func requireExcursionUnlocked(ctx context.Context, suid string) error {
	return viber.RequireFunctionUnlocked(ctx, suid, penum.FunctionLockType_FunctionLockType_Excursion)
}

func findExcursionStateOrEmpty(ctx context.Context, suid string) (*umodel.UserExcursionState, error) {
	state, err := opuser.FindUserExcursionState(ctx, suid)
	if err != nil {
		if !errors.Is(err, mongo.ErrNoDocuments) {
			return nil, err
		}
		state = &umodel.UserExcursionState{SUID: suid, OfferedPlaceIds: []string{}}
	}
	return state, nil
}
