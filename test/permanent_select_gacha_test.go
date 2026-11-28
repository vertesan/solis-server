package test

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/vertesan/solis-server/internal/db/model/solis/smodel"
	"github.com/vertesan/solis-server/internal/db/store/opmaster"
	"github.com/vertesan/solis-server/internal/db/store/opsolis"
	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/proto/penum"
	"github.com/vertesan/solis-server/internal/proto/pmaster"
	"github.com/vertesan/solis-server/internal/proto/ptransaction"
	"github.com/vertesan/solis-server/internal/utils/crypto"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

func TestPermanentSelectGachaScenario(t *testing.T) {
	setupTestUser(t)
	const id = smodel.PermanentSelectGachaID
	ctx := t.Context()
	rotation, err := opsolis.FindGachaCatalog(ctx)
	if err != nil {
		t.Fatal(err)
	}
	master, err := opmaster.FindGacha(ctx, id)
	if err != nil && !errors.Is(err, mongo.ErrNoDocuments) {
		t.Fatal(err)
	}
	client := papi.NewGachaClient(testConfig.GrpcConn)
	home := profileCall(t, papi.NewHomeClient(testConfig.GrpcConn).Enter, &papi.HomeEnterRequest{})
	if master == nil || !slices.Contains(rotation.GachaIds, id) {
		list := profileCall(t, client.List, &papi.Empty{})
		if slices.Contains(testGachaInfoIDs(home.GachaInfos), id) || slices.Contains(testGachaInfoIDs(list.Gachas), id) {
			t.Fatal("removed select banner is still visible")
		}
		return
	}
	cards, err := opmaster.FindAllCards(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var eligible []string
	for _, card := range cards {
		if card.InitialRarity == 5 {
			eligible = append(eligible, card.Id)
		}
	}
	slices.Sort(eligible)
	if master.Name != "セレクトガチャ" || master.SelectPickupAmount != 5 || !slices.Equal(master.SelectCardIds, eligible) ||
		master.ViewConditionId != "" || master.UnlockConditionId != "" || master.IsPeriodDisplay {
		t.Fatal("permanent select banner has an incorrect pool or availability")
	}
	if len(eligible) < 6 {
		t.Fatal("reselection scenario needs six eligible cards")
	}
	if len(master.ButtonIds) != 2 {
		t.Fatalf("unexpected buttons: %v", master.ButtonIds)
	}
	rows := map[string]map[string]proto.Message{"Gacha": {id: master}, "GachaButton": {}}
	if master.ExchangeResourceType != penum.ResourceType_ResourceType_Item || master.ExchangeResourceId != smodel.PermanentSelectPointID || len(master.ExchangeIds) != len(eligible) {
		t.Fatal("permanent banner lacks its point item or exchange offers")
	}
	point, err := opmaster.FindItem(ctx, master.ExchangeResourceId)
	if err != nil || point.GetType() != penum.ItemType_ItemType_GachaPoint {
		t.Fatalf("missing permanent gacha point item: %v", err)
	}
	rows["Item"] = map[string]proto.Message{point.Id: point}
	rows["GachaExchange"] = map[string]proto.Message{}
	offers, err := opmaster.FindAllGachaExchanges(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, offer := range offers {
		if offer.GachaId == id {
			rows["GachaExchange"][offer.Id] = offer
		}
	}
	for i, cardID := range eligible {
		exchangeID := smodel.PermanentSelectExchangeID(cardID)
		offer, ok := rows["GachaExchange"][exchangeID].(*pmaster.GachaExchange)
		if !ok || master.ExchangeIds[i] != exchangeID || offer.RequiredResourceAmount != 200 || offer.RewardId != "rd_auto;card;"+cardID+";1" {
			t.Fatalf("missing or incorrect 200-point offer for %s", cardID)
		}
	}
	for _, buttonID := range master.ButtonIds {
		button, err := opmaster.FindGachaButton(ctx, buttonID)
		if err != nil || button.GetGachaId() != id {
			t.Fatalf("button %s: %v", buttonID, err)
		}
		rows["GachaButton"][buttonID] = button
	}
	tag := profileCall(t, papi.NewMasterClient(testConfig.GrpcConn).Get, &papi.Empty{}).GetMasterTag()
	for _, pack := range tag.GetMasterTagPacks() {
		if expected, ok := rows[pack.Type]; ok {
			checkSelectGachaDownload(t, pack, expected)
			delete(rows, pack.Type)
		}
	}
	if len(rows) != 0 {
		t.Fatal("client manifest is missing a select gacha pack")
	}

	if !slices.Contains(testGachaInfoIDs(home.GachaInfos), id) {
		t.Fatal("new account cannot see the select gacha on Home")
	}
	grpcCtx, cancel, err := getFullGrpcCtx()
	if err != nil {
		t.Fatal(err)
	}
	defer cancel()
	for _, bad := range [][]string{eligible[:4], {eligible[0], eligible[0], eligible[1], eligible[2], eligible[3]}, {eligible[0], eligible[1], eligible[2], eligible[3], "missing-card"}} {
		if _, err := client.SelectCard(grpcCtx, &papi.GachaSelectCardRequest{GachaId: id, SelectedCardIds: bad}); status.Code(err) != codes.InvalidArgument {
			t.Fatalf("invalid pickup list accepted: %v", err)
		}
	}
	if err := opuser.UpsertUserBalance(ctx, testConfig.TestUserSuid, &ptransaction.UserBalance{FreeBalance: 3000}); err != nil {
		t.Fatal(err)
	}
	// The single and ten draws below take this account from 189 to 200.
	setCardTrainingItem(t, point.Id, 189)
	target := &papi.GachaExchangeRequest{GachaExchangeId: smodel.PermanentSelectExchangeID(eligible[1]), Count: 1}
	profileReject(t, codes.FailedPrecondition, client.Exchange, target)
	for i, selection := range [][]string{eligible[:5], eligible[1:6]} {
		profileCall(t, client.SelectCard, &papi.GachaSelectCardRequest{GachaId: id, SelectedCardIds: selection})
		list := profileCall(t, client.List, &papi.Empty{})
		index := slices.IndexFunc(list.Gachas, func(info *papi.GachaInfo) bool { return info.Id == id })
		if index < 0 || !list.Gachas[index].Unlocked || !slices.Equal(list.Gachas[index].SelectedCardIds, selection) {
			t.Fatal("gacha list lost the user's current pickups")
		}
		var offerIDs []string
		for _, offer := range list.Gachas[index].Exchanges {
			offerIDs = append(offerIDs, offer.Id)
		}
		if len(offerIDs) != len(selection) {
			t.Fatalf("got %d offers for %d pickups", len(offerIDs), len(selection))
		}
		for _, picked := range selection {
			if !slices.Contains(offerIDs, smodel.PermanentSelectExchangeID(picked)) {
				t.Fatalf("missing selected pickup offer for %s", picked)
			}
		}
		profileReject(t, codes.ResourceExhausted, client.Exchange, target)
		chances := profileCall(t, client.Probability, &papi.GachaProbabilityRequest{GachaId: id})
		var pickups []string
		for _, entry := range chances.ProbabilityInfos {
			if entry.IsRatioUp && entry.Probability > 0 {
				pickups = append(pickups, entry.ResourceId)
			}
		}
		slices.Sort(pickups)
		if !slices.Equal(pickups, selection) {
			t.Fatal("advertised pickups differ from selection")
		}
		draw := profileCall(t, client.Draw, &papi.GachaDrawRequest{GachaButtonId: master.ButtonIds[i], ExecCount: 1})
		if len(draw.Rewards) != []int{1, 10}[i] {
			t.Fatalf("unexpected number of rewards: %d", len(draw.Rewards))
		}
		earned := findTestGachaRewardResult(draw.DrawRewardResults, penum.ResourceType_ResourceType_Item, point.Id)
		stack := findTestUpdatedGachaItem(draw.CommonResponse.UpdatedData, point.Id, 0)
		if earned.GetAmountI64() != int64(len(draw.Rewards)) || stack.GetAmount() != []int64{190, 200}[i] || earned.GetAfterAmount() != stack.GetAmount() {
			t.Fatal("permanent banner did not credit one point per drawn card")
		}
	}
	profileReject(t, codes.FailedPrecondition, client.Exchange, &papi.GachaExchangeRequest{GachaExchangeId: smodel.PermanentSelectExchangeID(eligible[0]), Count: 1})
	got := profileCall(t, client.Exchange, target)
	if got.Exchange.GetExchangedCount() != 1 || len(got.ConsumptionResults) != 1 || got.ConsumptionResults[0].AfterAmount != 0 ||
		findTestGachaRewardResult(got.RewardResults, penum.ResourceType_ResourceType_Card, eligible[1]) == nil {
		t.Fatal("exchange did not deliver the selected card for 200 permanent points")
	}
	withoutTarget := append([]string{eligible[0]}, eligible[2:6]...)
	profileCall(t, client.SelectCard, &papi.GachaSelectCardRequest{GachaId: id, SelectedCardIds: withoutTarget})
	profileReject(t, codes.FailedPrecondition, client.Exchange, target)
	home = profileCall(t, papi.NewHomeClient(testConfig.GrpcConn).Enter, &papi.HomeEnterRequest{})
	for _, info := range home.GachaInfos {
		if info.Id == id && (len(info.Exchanges) != 5 || slices.ContainsFunc(info.Exchanges, func(e *papi.GachaExchangeInfo) bool { return e.Id == target.GachaExchangeId })) {
			t.Fatal("Home/Enter exposed a previously exchanged, deselected pickup")
		}
	}
	profileCall(t, client.SelectCard, &papi.GachaSelectCardRequest{GachaId: id, SelectedCardIds: eligible[:5]})
	restored := profileCall(t, client.List, &papi.Empty{})
	for _, info := range restored.Gachas {
		if info.Id == id && !slices.ContainsFunc(info.Exchanges, func(e *papi.GachaExchangeInfo) bool { return proto.Equal(e, got.Exchange) }) {
			t.Fatal("reselection lost the card's exchange history")
		}
	}
	const kizuna = "card-suz-05-link-00"
	selection := []string{kizuna}
	for _, candidate := range eligible {
		if candidate != kizuna {
			selection = append(selection, candidate)
		}
		if len(selection) == 5 {
			break
		}
	}
	profileCall(t, client.SelectCard, &papi.GachaSelectCardRequest{GachaId: id, SelectedCardIds: selection})
	setCardTrainingItem(t, point.Id, 400)
	pair := profileCall(t, client.Exchange, &papi.GachaExchangeRequest{GachaExchangeId: smodel.PermanentSelectExchangeID(kizuna), Count: 2})
	awakened := pair.CommonResponse.UpdatedData.Cards
	if len(awakened) != 1 || awakened[0].CardId != kizuna || awakened[0].EvolutionLevel != 1 || awakened[0].SkillId4 != "sk-suz-05-link-00-4" {
		t.Fatal("exchanging two selected Kizuna copies did not awaken the card")
	}
	balance, err := opuser.FindUserBalance(ctx, testConfig.TestUserSuid)
	if err != nil || balance.GetFreeBalance() != 0 {
		t.Fatalf("single and ten draws did not consume 3000 diamonds: %v", err)
	}
}

func checkSelectGachaDownload(t *testing.T, pack *ptransaction.MasterTagPack, expected map[string]proto.Message) {
	t.Helper()
	path, err := url.Parse(pack.DownloadUrl)
	if err != nil {
		t.Fatal(err)
	}
	response, err := http.Get(testConfig.HttpUrl + path.EscapedPath())
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	file, err := os.Create(filepath.Join(t.TempDir(), pack.FileName))
	if err != nil {
		t.Fatal(err)
	}
	hash := sha256.New()
	size, err := io.Copy(io.MultiWriter(hash, file), io.LimitReader(response.Body, int64(pack.FileSize)+1))
	closeErr := file.Close()
	if err != nil || closeErr != nil || response.StatusCode != http.StatusOK || size != int64(pack.FileSize) || hex.EncodeToString(hash.Sum(nil)) != pack.FileName {
		t.Fatalf("download did not match %s manifest", pack.Type)
	}
	err = crypto.IterateMasterDb(t.Context(), file.Name(), pack.CryptoKey, pack.Type, func(row map[string]any) error {
		id, _ := row["Id"].(string)
		if want := expected[id]; want != nil {
			got := want.ProtoReflect().New().Interface()
			if err := proto.Unmarshal(row["data"].([]byte), got); err != nil {
				return err
			}
			if !proto.Equal(got, want) {
				t.Fatalf("client/master record mismatch for %s", id)
			}
			delete(expected, id)
		}
		return nil
	})
	if err != nil || len(expected) != 0 {
		t.Fatalf("missing or unreadable client %s entries: %v", pack.Type, err)
	}
}
