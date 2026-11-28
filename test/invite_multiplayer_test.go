package test

import (
	"github.com/vertesan/solis-server/internal/db/store/opmaster"
	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/proto/penum"
	"github.com/vertesan/solis-server/internal/proto/ptransaction"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"testing"
	"time"
)

func TestInviteMultiplayerScenario(t *testing.T) {
	setupTestUser(t)
	ctx := t.Context()
	host, code, caller := socialTestAccount(t)
	client := papi.NewInviteClient(testConfig.GrpcConn)
	entry := &papi.InviteEnterCodeRequest{InviteCode: code}
	profileReject(t, codes.PermissionDenied, client.EnterCode, entry)
	areas, err := opmaster.FindAllAreas(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range areas {
		if a.Type != penum.AreaType_AreaType_Main {
			continue
		}
		for _, id := range []string{testConfig.TestUserSuid, host} {
			if err := opuser.UpsertUserArea(ctx, id, &ptransaction.UserArea{AreaId: a.Id, ClearQuestCount: int32(len(a.QuestIds)), LastClearedTime: time.Now().UnixMilli()}); err != nil {
				t.Fatal(err)
			}
		}
	}
	top, err := client.Top(caller, &papi.Empty{})
	if err != nil || top.GetInviteCode() != code {
		t.Fatalf("host invite code %v", err)
	}
	before, err := opuser.FindAllUserGifts(ctx, testConfig.TestUserSuid)
	if err != nil {
		t.Fatal(err)
	}
	guest := profileCall(t, client.EnterCode, entry)
	if guest.CommonResponse.UpdatedData.User.InviteHostUserId != code {
		t.Fatal("invitation missing")
	}
	profileReject(t, codes.FailedPrecondition, client.EnterCode, entry)
	gifts, err := opuser.FindAllUserGifts(ctx, testConfig.TestUserSuid)
	if err != nil || len(gifts) != len(before)+1 {
		t.Fatal("guest reward was not delivered exactly once")
	}
	_, err = client.EnterCode(caller, &papi.InviteEnterCodeRequest{InviteCode: testConfig.TestUserPublicId})
	if status.Code(err) != codes.FailedPrecondition {
		t.Fatalf("invitation cycle accepted: %v", err)
	}
	top, err = client.Top(caller, &papi.Empty{})
	if err != nil || len(top.GetGuestInfos()) != 1 || top.GuestInfos[0].UserId != testConfig.TestUserPublicId || top.GuestInfos[0].ClearQuestMainAreaCount < 25 {
		t.Fatal("host guest progression missing")
	}
	request := &papi.InviteReceiveHostRewardsRequest{UserIds: []string{testConfig.TestUserPublicId}}
	result, err := client.ReceiveHostRewards(caller, request)
	if err != nil || len(result.GetResults()) != 1 || result.Results[0].AmountI64 != 200 {
		t.Fatalf("wrong referral rewards %v: %v", result, err)
	}
	again, err := client.ReceiveHostRewards(caller, request)
	if err != nil || len(again.GetResults()) != 0 {
		t.Fatal("duplicate referral rewards")
	}
}
