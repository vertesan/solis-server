package migration

import (
	"context"
	"errors"

	"github.com/vertesan/solis-server/internal/db/store/opmaster"
	"github.com/vertesan/solis-server/internal/proto/penum"
	"github.com/vertesan/solis-server/internal/proto/pmaster"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"google.golang.org/protobuf/proto"
)

// Home's rouletteInfo describes the free draw. The client unlocks the button
// separately using the Roulette function lock and its downloaded Condition.
func disabledRouletteCondition(ctx context.Context) (*pmaster.Condition, error) {
	const id = "cd-function_lock-roulette"
	lock, err := opmaster.FindFunctionLock(ctx, penum.FunctionLockType_FunctionLockType_Roulette)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if lock.UnlockConditionId != id {
		// An administrator may use a different, shared condition for this lock.
		return nil, nil
	}
	condition, err := opmaster.FindCondition(ctx, id)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	disabled := &pmaster.ConditionSetting{Term: &pmaster.ConditionTerm{NowBefore: 1}}
	if len(condition.Settings) == 1 && proto.Equal(condition.Settings[0], disabled) {
		return nil, nil
	}
	condition.Settings = []*pmaster.ConditionSetting{disabled}
	return condition, nil
}
