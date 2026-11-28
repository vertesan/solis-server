package viber

import (
	"context"
	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"time"
)

func CurrentHierarchyRank(ctx context.Context, suid string) (int32, error) {
	h, err := opuser.FindUserHierarchy(ctx, suid)
	if err != nil {
		return 0, err
	}
	score, err := HierarchyTotalPoint(h)
	if err != nil {
		return 0, err
	}
	return DivisionRank(ctx, opuser.HierarchyBoard, "", suid, score)
}
func DivisionRank(ctx context.Context, b opuser.Leaderboard, key, suid string, score int64) (int32, error) {
	user, err := opuser.FindUser(ctx, suid)
	if err != nil {
		return 0, err
	}
	if b == opuser.HierarchyBoard && user.DivisionMovedTime > time.Now().Add(-opuser.VenusMoveDelay).UnixMilli() {
		return 0, nil
	}
	return b.Position(ctx, user.DivisionId, key, suid, score, nil)
}
