package test

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/vertesan/solis-server/internal/db/model/solis/smodel"
	"github.com/vertesan/solis-server/internal/db/model/user/umodel"
	"github.com/vertesan/solis-server/internal/db/store/opmaster"
	"github.com/vertesan/solis-server/internal/db/store/opsolis"
	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/proto/penum"
	"github.com/vertesan/solis-server/internal/proto/pmaster"
	"github.com/vertesan/solis-server/internal/proto/ptransaction"
	"github.com/vertesan/solis-server/internal/utils/crypto"
	"google.golang.org/grpc/codes"
	"google.golang.org/protobuf/proto"
)

func TestPermanentSelectGachaScenario(t *testing.T) {
	setupTestUser(t)
	ctx := t.Context()
	client := papi.NewGachaClient(testConfig.GrpcConn)
	homeClient := papi.NewHomeClient(testConfig.GrpcConn)
	home := profileCall(t, homeClient.Enter, &papi.HomeEnterRequest{})
	list := profileCall(t, client.List, &papi.Empty{})
	rotation, err := opsolis.FindGachaCatalog(ctx)
	if err != nil {
		t.Fatal(err)
	}
	masters, err := opmaster.FindAllGachas(ctx)
	if err != nil {
		t.Fatal(err)
	}
	byID := make(map[string]*pmaster.Gacha, len(masters))
	for _, master := range masters {
		byID[master.Id] = master
	}
	// Installations may remove individual banners and may disable all three.
	var active []string
	for _, id := range smodel.PermanentSelectGachaIDs() {
		visible := byID[id] != nil && slices.Contains(rotation.GachaIds, id)
		if slices.Contains(testGachaInfoIDs(home.GachaInfos), id) != visible ||
			slices.Contains(testGachaInfoIDs(list.Gachas), id) != visible {
			t.Fatalf("unexpected visibility for %s", id)
		}
		if visible {
			active = append(active, id)
		}
	}
	if len(active) == 0 {
		return
	}
	if byID[smodel.PermanentSelectGachaID] != nil || slices.Contains(rotation.GachaIds, smodel.PermanentSelectGachaID) {
		t.Fatal("retired combined banner is still installed with its replacement")
	}

	// Build expected membership independently from the migration code.
	characters, err := opmaster.FindAllCharacters(ctx)
	if err != nil {
		t.Fatal(err)
	}
	groupByCharacter := map[string]string{}
	for _, c := range characters {
		groupByCharacter[c.Id] = c.CharacterGroupId
	}
	cards, err := opmaster.FindAllCards(ctx)
	if err != nil {
		t.Fatal(err)
	}
	eligible := map[string][]string{}
	historySamples := map[string]string{}
	for _, card := range cards {
		id := smodel.PermanentSelectOthersID
		switch groupByCharacter[card.CharacterId] {
		case "character_group_2", "character_group_3":
			id = smodel.PermanentSelectSunnyTrinityID
		case "character_group_1", "character_group_4":
			id = smodel.PermanentSelectTsukiLizNoirID
		}
		if card.InitialRarity == 5 {
			eligible[id] = append(eligible[id], card.Id)
		}
		if card.InitialRarity == 3 || historySamples[id] == "" && card.InitialRarity == 5 {
			historySamples[id] = card.Id
		}
	}
	checkSelectGachaHistory(t, client, active, historySamples)
	point, err := opmaster.FindItem(ctx, smodel.PermanentSelectPointID)
	if err != nil || point.GetType() != penum.ItemType_ItemType_GachaPoint {
		t.Fatalf("missing shared permanent gacha point item: %v", err)
	}
	rows := map[string]map[string]proto.Message{
		"Gacha": {}, "GachaButton": {}, "GachaExchange": {}, "Item": {point.Id: point},
	}
	offers, err := opmaster.FindAllGachaExchanges(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, offer := range offers {
		if slices.Contains(active, offer.GachaId) {
			rows["GachaExchange"][offer.Id] = offer
		}
	}
	sources := map[string]string{
		smodel.PermanentSelectSunnyTrinityID: "gacha-fs-select-25-0927",
		smodel.PermanentSelectTsukiLizNoirID: "gacha-rev-select-01-23-0330",
		smodel.PermanentSelectOthersID:       "gacha-rev-select-01-25-1129",
	}
	for _, id := range active {
		master := byID[id]
		pool := eligible[id]
		slices.Sort(pool)
		if master.SelectPickupAmount != 5 || !slices.Equal(master.SelectCardIds, pool) || len(pool) < 6 ||
			master.ViewConditionId != "" || master.UnlockConditionId != "" || master.IsPeriodDisplay {
			t.Fatalf("incorrect pickup pool or availability for %s", id)
		}
		source := byID[sources[id]]
		if source == nil || master.AssetId == "" || master.BannerAssetId == "" ||
			master.AssetId != source.AssetId || master.BannerAssetId != source.BannerAssetId || master.ScreenAssetId != source.ScreenAssetId {
			t.Fatalf("incorrect artwork for %s", id)
		}
		if master.ExchangeResourceId != point.Id || master.ExchangeResourceType != penum.ResourceType_ResourceType_Item || len(master.ExchangeIds) != len(pool) {
			t.Fatalf("incorrect exchanges or currency for %s", id)
		}
		rows["Gacha"][id] = master
		for i, cardID := range pool {
			exchangeID := smodel.PermanentSelectExchangeID(cardID)
			offer, ok := rows["GachaExchange"][exchangeID].(*pmaster.GachaExchange)
			if !ok || offer.GachaId != id || master.ExchangeIds[i] != exchangeID || offer.RequiredResourceAmount != 200 || offer.RewardId != "rd_auto;card;"+cardID+";1" {
				t.Fatalf("incorrect 200-point offer for %s / %s", id, cardID)
			}
		}
		if len(master.ButtonIds) != 2 {
			t.Fatalf("wrong draw button count for %s", id)
		}
		for i, count := range []int32{1, 10} {
			buttonID := smodel.PermanentSelectButtonID(id, count)
			button, err := opmaster.FindGachaButton(ctx, buttonID)
			if err != nil || master.ButtonIds[i] != buttonID || button.GetGachaId() != id || button.GetDrawCount() != count {
				t.Fatalf("incorrect %s draw button %s: %v", id, buttonID, err)
			}
			rows["GachaButton"][buttonID] = button
		}
	}
	tag := profileCall(t, papi.NewMasterClient(testConfig.GrpcConn).Get, &papi.Empty{}).GetMasterTag()
	for _, pack := range tag.GetMasterTagPacks() {
		if expected, ok := rows[pack.Type]; ok {
			checkSelectGachaDownload(t, pack, expected)
			delete(rows, pack.Type)
		}
	}
	if len(rows) != 0 {
		t.Fatal("client manifest missing grouped select banner masters")
	}

	picks := map[string][]string{}
	for _, id := range active {
		pool := eligible[id]
		bad := [][]string{pool[:4], {pool[0], pool[0], pool[1], pool[2], pool[3]}, {pool[0], pool[1], pool[2], pool[3], "missing-card"}}
		for _, other := range smodel.PermanentSelectGachaIDs() {
			if other != id && len(eligible[other]) != 0 {
				bad = append(bad, []string{pool[0], pool[1], pool[2], pool[3], eligible[other][0]})
				break
			}
		}
		for _, selection := range bad {
			profileReject(t, codes.InvalidArgument, client.SelectCard, &papi.GachaSelectCardRequest{GachaId: id, SelectedCardIds: selection})
		}
		picks[id] = pool[:5]
		profileCall(t, client.SelectCard, &papi.GachaSelectCardRequest{GachaId: id, SelectedCardIds: picks[id]})
	}
	list = profileCall(t, client.List, &papi.Empty{})
	for id, selection := range picks {
		info := testSelectBanner(t, list.Gachas, id)
		if !slices.Equal(info.SelectedCardIds, selection) || len(info.Exchanges) != len(selection) {
			t.Fatalf("%s lost its five selections or exchanges", id)
		}
		for _, cardID := range selection {
			exchangeID := smodel.PermanentSelectExchangeID(cardID)
			if !slices.ContainsFunc(info.Exchanges, func(e *papi.GachaExchangeInfo) bool { return e.Id == exchangeID }) {
				t.Fatalf("missing exchange for %s / %s", id, cardID)
			}
		}
		prob := profileCall(t, client.Probability, &papi.GachaProbabilityRequest{GachaId: id})
		var pickups []string
		for _, entry := range prob.ProbabilityInfos {
			if entry.IsRatioUp && entry.Probability > 0 {
				pickups = append(pickups, entry.ResourceId)
			}
		}
		slices.Sort(pickups)
		if !slices.Equal(pickups, selection) {
			t.Fatalf("%s advertised the wrong rate-up cards", id)
		}
	}

	// Earn the final 11 points on two different banners and spend them together.
	// If the operator has just one enabled, its two buttons still share that balance.
	setCardTrainingItem(t, point.Id, 189)
	setDiamondTestBalance(t, 3000, 0)
	first, last := active[0], active[len(active)-1]
	target := &papi.GachaExchangeRequest{GachaExchangeId: smodel.PermanentSelectExchangeID(picks[first][0]), Count: 1}
	for i, button := range []string{byID[first].ButtonIds[0], byID[last].ButtonIds[1]} {
		profileReject(t, codes.ResourceExhausted, client.Exchange, target)
		draw := profileCall(t, client.Draw, &papi.GachaDrawRequest{GachaButtonId: button, ExecCount: 1})
		stack := findTestUpdatedGachaItem(draw.CommonResponse.UpdatedData, point.Id, 0)
		wantCount := []int64{1, 10}[i]
		gain := findTestGachaRewardResult(draw.DrawRewardResults, penum.ResourceType_ResourceType_Item, point.Id)
		if int64(len(draw.Rewards)) != wantCount || gain.GetAmountI64() != wantCount || stack.GetAmount() != []int64{190, 200}[i] {
			t.Fatalf("incorrect draw or permanent point balance for %s", button)
		}
	}
	if balance, err := opuser.FindUserBalance(ctx, testConfig.TestUserSuid); err != nil || balance.FreeBalance != 0 {
		t.Fatalf("single and ten draws did not cost 3000 diamonds: %v", err)
	}
	got := profileCall(t, client.Exchange, target)
	if got.Exchange.GetExchangedCount() != 1 || len(got.ConsumptionResults) != 1 || got.ConsumptionResults[0].AfterAmount != 0 ||
		findTestGachaRewardResult(got.RewardResults, penum.ResourceType_ResourceType_Card, picks[first][0]) == nil {
		t.Fatal("exchange failed to grant the chosen card for 200 shared points")
	}
	profileCall(t, client.SelectCard, &papi.GachaSelectCardRequest{GachaId: first, SelectedCardIds: eligible[first][1:6]})
	profileReject(t, codes.FailedPrecondition, client.Exchange, target)
	home = profileCall(t, homeClient.Enter, &papi.HomeEnterRequest{})
	if info := testSelectBanner(t, home.GachaInfos, first); len(info.Exchanges) != 5 || slices.ContainsFunc(info.Exchanges, func(e *papi.GachaExchangeInfo) bool { return e.Id == target.GachaExchangeId }) {
		t.Fatal("Home exposed a previously redeemed, deselected offer")
	}
	profileCall(t, client.SelectCard, &papi.GachaSelectCardRequest{GachaId: first, SelectedCardIds: picks[first]})
	info := testSelectBanner(t, profileCall(t, client.List, &papi.Empty{}).Gachas, first)
	if !slices.ContainsFunc(info.Exchanges, func(e *papi.GachaExchangeInfo) bool { return proto.Equal(e, got.Exchange) }) {
		t.Fatal("reselection lost the redeemed offer's purchase count")
	}

	const kizuna = "card-suz-05-link-00"
	if id := smodel.PermanentSelectTsukiLizNoirID; slices.Contains(active, id) && slices.Contains(eligible[id], kizuna) {
		selection := []string{kizuna}
		for _, cardID := range eligible[id] {
			if cardID != kizuna {
				selection = append(selection, cardID)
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
			t.Fatal("exchanging two grouped Kizuna copies did not awaken the card")
		}
	}
}

func testSelectBanner(t *testing.T, infos []*papi.GachaInfo, id string) *papi.GachaInfo {
	t.Helper()
	for _, info := range infos {
		if info.Id == id {
			return info
		}
	}
	t.Fatalf("missing select banner %s", id)
	return nil
}

func checkSelectGachaHistory(t *testing.T, client papi.GachaClient, active []string, cardByBanner map[string]string) {
	t.Helper()
	gachaType := penum.GachaType_GachaType_Normal
	cardType := penum.ResourceType_ResourceType_Card
	saved := &umodel.UserGachaHistory{SUID: testConfig.TestUserSuid, GachaType: gachaType}
	for i, id := range active {
		saved.Histories = append(saved.Histories, &papi.GachaHistory{
			GachaId: smodel.PermanentSelectGachaID, GachaType: gachaType, ResourceType: cardType,
			ResourceId: cardByBanner[id], Amount: 1, DrawTime: 100 - int64(i),
		})
	}
	// A missing historical card or a different original banner should not
	// inherit the ID from another row.
	saved.Histories = append(saved.Histories,
		&papi.GachaHistory{GachaId: smodel.PermanentSelectGachaID, GachaType: gachaType, ResourceType: cardType, ResourceId: "unavailable-card", Amount: 1},
		&papi.GachaHistory{GachaId: active[0], GachaType: gachaType, ResourceType: cardType, ResourceId: cardByBanner[active[0]], Amount: 1},
	)
	if err := opuser.UpsertUserGachaHistory(t.Context(), saved); err != nil {
		t.Fatal(err)
	}
	result := profileCall(t, client.History, &papi.GachaHistoryRequest{GachaType: gachaType})
	persisted, err := opuser.FindUserGachaHistory(t.Context(), saved.SUID, gachaType)
	if err != nil || len(result.Histories) != len(saved.Histories) || len(persisted.Histories) != len(saved.Histories) {
		t.Fatalf("history row count changed: %v", err)
	}
	for i, row := range saved.Histories {
		want := proto.Clone(row).(*papi.GachaHistory)
		if i < len(active) {
			want.GachaId = active[i]
		}
		if !proto.Equal(result.Histories[i], want) || !proto.Equal(persisted.Histories[i], row) {
			t.Fatalf("incorrect history projection or stored banner for row %d", i)
		}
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
