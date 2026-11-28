package viber

import (
	"context"
	"time"

	"github.com/vertesan/solis-server/internal/db/store/opmaster"
	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"github.com/vertesan/solis-server/internal/proto/penum"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func RequireFunctionUnlocked(ctx context.Context, suid string, feature penum.FunctionLockType) error {
	lock, err := opmaster.FindFunctionLock(ctx, feature)
	if err != nil {
		return err
	}
	user, err := opuser.FindUser(ctx, suid)
	if err != nil {
		return err
	}
	if user.GetManagerLevel() < lock.GetRequiredManagerLevel() {
		return status.Errorf(codes.PermissionDenied, "%s is locked", feature)
	}
	unlocked, err := NewCommerceConditionEvaluator(ctx, suid, time.Now().UnixMilli()).Satisfied(lock.GetUnlockConditionId())
	if err != nil {
		return err
	}
	if !unlocked {
		return status.Errorf(codes.PermissionDenied, "%s is locked", feature)
	}
	return nil
}
