package test

import (
	"context"
	"strconv"
	"testing"
	"time"

	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/proto/ptransaction"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

func TestRefundScenario(t *testing.T) {
	client := papi.NewRefundClient(testConfig.GrpcConn)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	term, err := client.GetTerm(ctx, &papi.Empty{})
	if err != nil {
		t.Fatal(err)
	}
	// The title screen can check the timetable before login. Keep the captured
	// gaps (milliseconds) between shop closure, opening and closing of refunds.
	if term.ShopInvalidStartDatetime < time.Date(2090, 1, 1, 0, 0, 0, 0, time.UTC).UnixMilli() ||
		term.StartDatetime-term.ShopInvalidStartDatetime != 1_796_050_800_000-1_793_329_200_000 ||
		term.EndDatetime-term.StartDatetime != 1_803_869_999_000-1_796_050_800_000 {
		t.Fatalf("unexpected refund timetable: %v", term)
	}
	basic, cancelBasic := getBasicGrpcCtx()
	defer cancelBasic()
	if _, err := client.GetPaidStone(basic, &papi.Empty{}); status.Code(err) != codes.Unauthenticated {
		t.Fatalf("unauthenticated balance query returned %v", err)
	}
	setupTestUser(t)
	full, cancelFull, err := getFullGrpcCtx()
	if err != nil {
		t.Fatal(err)
	}
	defer cancelFull()
	for _, paid := range []int32{0, 4321} {
		balance := &ptransaction.UserBalance{PaidBalance: paid, FreeBalance: 9876}
		if err := opuser.UpsertUserBalance(t.Context(), testConfig.TestUserSuid, balance); err != nil {
			t.Fatal(err)
		}
		resp, err := client.GetPaidStone(full, &papi.Empty{})
		if err != nil {
			t.Fatal(err)
		}
		if resp.TotalPaidStone != strconv.FormatInt(int64(paid), 10) || resp.RefundRequestUrl != "" {
			t.Fatalf("unexpected paid stone response: %v", resp)
		}
		current, err := opuser.FindUserBalance(t.Context(), testConfig.TestUserSuid)
		if err != nil || !proto.Equal(balance, current) {
			t.Fatalf("balance after refund query: %v, %v", current, err)
		}
	}
}
