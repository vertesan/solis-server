package test

import (
	"slices"
	"testing"
	"time"

	"github.com/vertesan/solis-server/internal/db/model/solis/smodel"
	"github.com/vertesan/solis-server/internal/db/model/solis/sname"
	"github.com/vertesan/solis-server/internal/db/store/opsolis"
	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/proto/penum"
	"github.com/vertesan/solis-server/internal/proto/ptransaction"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

func TestGachaExchangeScenario(t *testing.T) {
	const banner = "gacha-rev-select-01-24-0131"
	const points = "item-gacha_point-rev-select-01-24-0131"
	const offer = "exc-gacha-gacha-rev-select-01-24-0131-07"
	const cardID = "card-kan-05-idol-03"
	setupTestUser(t)
	backupMakinoCatalogCollections(t, sname.GachaCatalog)
	ctx, suid := t.Context(), testConfig.TestUserSuid
	client := papi.NewGachaClient(testConfig.GrpcConn)
	request := &papi.GachaExchangeRequest{GachaExchangeId: offer, Count: 2}
	if err := opsolis.UpsertGachaCatalog(ctx, &smodel.GachaCatalog{}); err != nil {
		t.Fatal(err)
	}
	profileReject(t, codes.PermissionDenied, client.Exchange, request)
	if err := opsolis.UpsertGachaCatalog(ctx, &smodel.GachaCatalog{GachaIds: []string{banner}, IgnoreOfficialDates: true}); err != nil {
		t.Fatal(err)
	}
	profileReject(t, codes.InvalidArgument, client.Exchange, &papi.GachaExchangeRequest{GachaExchangeId: offer})
	profileReject(t, codes.NotFound, client.Exchange, &papi.GachaExchangeRequest{GachaExchangeId: "unknown", Count: 1})
	profileCall(t, client.List, &papi.Empty{})
	addPoints := func(amount, expiry int64) {
		t.Helper()
		if err := opuser.UpsertUserItem(ctx, suid, &ptransaction.UserItem{ItemId: points, Amount: amount, ExpiredTime: expiry}); err != nil {
			t.Fatal(err)
		}
	}
	addPoints(400, time.Now().Add(-time.Hour).UnixMilli())
	addPoints(160, time.Now().Add(time.Hour).UnixMilli())
	addPoints(239, 0)
	profileReject(t, codes.ResourceExhausted, client.Exchange, request)
	addPoints(240, 0)
	result := profileCall(t, client.Exchange, request)
	if result.Exchange.GetId() != offer || result.Exchange.GetExchangedCount() != 2 || result.Exchange.GetExchangedTime() <= 0 {
		t.Fatalf("unexpected exchange state: %v", result.Exchange)
	}
	if len(result.ConsumptionResults) != 2 || result.ConsumptionResults[0].Amount != 160 || result.ConsumptionResults[1].Amount != 240 {
		t.Fatalf("unexpected point deductions: %v", result.ConsumptionResults)
	}
	card := findTestGachaRewardResult(result.RewardResults, penum.ResourceType_ResourceType_Card, cardID)
	if !card.GetIsNew() || card.GetAmountI64() != 2 || len(card.GetDuplicateRewardResults()) == 0 {
		t.Fatalf("missing acquisition or duplicate reward: %v", card)
	}
	stored, err := opuser.FindUserCard(ctx, suid, cardID)
	if err != nil || len(result.CommonResponse.UpdatedData.Cards) != 1 || !proto.Equal(result.CommonResponse.UpdatedData.Cards[0], stored) {
		t.Fatalf("incorrect card post-image: %v", err)
	}
	list := profileCall(t, client.List, &papi.Empty{})
	if len(list.Gachas) != 1 || !slices.ContainsFunc(list.Gachas[0].Exchanges, func(e *papi.GachaExchangeInfo) bool { return proto.Equal(e, result.Exchange) }) {
		t.Fatal("Gacha/List lost the exchange count")
	}
	// This master offer has a lifetime limit of 200. Exercise its last purchase.
	state := list.Gachas[0]
	for _, e := range state.Exchanges {
		if e.Id == offer {
			e.ExchangedCount = 199
		}
	}
	if err := opuser.UpsertUserGachaInfo(ctx, suid, state); err != nil {
		t.Fatal(err)
	}
	addPoints(400, 0)
	profileReject(t, codes.FailedPrecondition, client.Exchange, request)
	request.Count = 1
	grpcCtx, cancel, err := getFullGrpcCtx()
	if err != nil {
		t.Fatal(err)
	}
	defer cancel()
	type outcome struct {
		result *papi.GachaExchangeResponse
		err    error
	}
	outcomes := make(chan outcome, 2)
	for range 2 {
		go func() {
			result, err := client.Exchange(grpcCtx, request)
			outcomes <- outcome{result, err}
		}()
	}
	successes := 0
	for range 2 {
		got := <-outcomes
		switch status.Code(got.err) {
		case codes.OK:
			successes++
			if got.result.Exchange.ExchangedCount != 200 || got.result.ConsumptionResults[0].AfterAmount != 200 {
				t.Fatalf("incorrect final exchange: %v", got.result.Exchange)
			}
		case codes.FailedPrecondition:
		default:
			t.Fatalf("competing exchange returned %v", got.err)
		}
	}
	if successes != 1 {
		t.Fatalf("%d exchanges claimed the last slot", successes)
	}
	profileReject(t, codes.FailedPrecondition, client.Exchange, request)

	// This historical Kizuna banner charges 100 points. Exchanging twice
	// must acquire and awaken the same card in a single transaction.
	const kizuna = "gacha-lm-set-bloom-25-1107"
	if err := opsolis.UpsertGachaCatalog(ctx, &smodel.GachaCatalog{GachaIds: []string{kizuna}, IgnoreOfficialDates: true}); err != nil {
		t.Fatal(err)
	}
	setCardTrainingItem(t, "item-gacha_point-lm-set-bloom-25-1107", 200)
	both := profileCall(t, client.Exchange, &papi.GachaExchangeRequest{GachaExchangeId: "exc-gacha-" + kizuna + "-01", Count: 2})
	awakened := findTestGachaRewardResult(both.RewardResults, penum.ResourceType_ResourceType_Card, "card-suz-05-link-00")
	if both.ConsumptionResults[0].Amount != 200 || !awakened.GetIsNew() || awakened.GetIncreasedAfterEvolutionLevel() != 1 ||
		len(both.CommonResponse.UpdatedData.Cards) != 1 || both.CommonResponse.UpdatedData.Cards[0].SkillId4 != "sk-suz-05-link-00-4" {
		t.Fatal("batch exchange did not charge the listed price and award the awakened card")
	}
}
