package test

import (
	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/proto/ptransaction"
	"testing"
)

func TestNotificationDefaultsScenario(t *testing.T) {
	setupTestUser(t)
	ctx := t.Context()
	id := testConfig.TestUserSuid
	client := papi.NewUserClient(testConfig.GrpcConn)
	fresh := profileCall(t, client.Get, &papi.Empty{})
	if fresh.GetUser().GetInviteHostUserId() != "" || fresh.ShowcaseLike.GetRewardLikeCount() != 30 || fresh.ShowcaseLike.DailyLikeCount != 0 {
		t.Fatal("unexpected invite or showcase wallet defaults")
	}
	// Ordinary refreshes preserve the spent wallet. A new JST day replenishes
	// three hearts and resets the daily like count exactly once.
	if err := opuser.UpsertUserShowcaseLike(ctx, id, &ptransaction.UserShowcaseLike{RewardLikeCount: 15, DailyLikeCount: 7}); err != nil {
		t.Fatal(err)
	}
	same := profileCall(t, client.Get, &papi.Empty{})
	if same.ShowcaseLike.RewardLikeCount != 15 || same.ShowcaseLike.DailyLikeCount != 7 {
		t.Fatal("same-day refresh changed wallet")
	}
	day := (fresh.User.LastLoginTime/1000 + 9*3600) / 86400
	for range 2 {
		w, err := opuser.RecoverShowcaseHearts(ctx, id, day+1, 30, 3)
		if err != nil || w.RewardLikeCount != 18 || w.DailyLikeCount != 0 {
			t.Fatalf("next day wallet: %v %v", w, err)
		}
	}
}
