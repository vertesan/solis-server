package test

import (
	"testing"

	"github.com/vertesan/solis-server/internal/db/model/solis/smodel"
	"github.com/vertesan/solis-server/internal/db/model/solis/sname"
	"github.com/vertesan/solis-server/internal/db/store/opmaster"
	"github.com/vertesan/solis-server/internal/db/store/opsolis"
	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/proto/penum"
	"github.com/vertesan/solis-server/internal/proto/ptransaction"
	"google.golang.org/grpc/codes"
	"google.golang.org/protobuf/proto"
)

func TestKizunaCardRewardSources(t *testing.T) {
	setupTestUser(t)
	ctx, suid := t.Context(), testConfig.TestUserSuid
	const cardID = "card-suz-05-link-00"
	const itemID = "test-kizuna-pair"
	backupMakinoCatalogCollections(t, sname.ShopCatalog, sname.ExchangeCatalog)
	shop, err := opsolis.FindShopCatalogEntry(ctx, "shop_top_shop")
	if err != nil {
		t.Fatal(err)
	}
	shop.Items = append(shop.Items, &papi.ShopItem{Id: itemID, RewardId: "rd_auto;card;" + cardID + ";2", Unlocked: true})
	if err := opsolis.UpsertShopCatalogEntry(ctx, shop); err != nil {
		t.Fatal(err)
	}
	result := profileCall(t, papi.NewShopClient(testConfig.GrpcConn).Purchase, &papi.ShopPurchaseRequest{ShopItemId: itemID})
	assertAwakened := func(results []*ptransaction.RewardResult, updated *papi.UpdatedData, id string) {
		t.Helper()
		var cards []*ptransaction.RewardResult
		for _, reward := range results {
			if reward.ResourceType == penum.ResourceType_ResourceType_Card && reward.ResourceId == id {
				cards = append(cards, reward)
			}
		}
		if len(cards) != 2 || !cards[0].IsNew || cards[1].IsNew || cards[1].IncreasedAfterEvolutionLevel != 1 || len(cards[1].DuplicateRewardResults) == 0 {
			t.Fatalf("missing first-copy or awakening rewards for %s", id)
		}
		stored, err := opuser.FindUserCard(ctx, suid, id)
		if err != nil || len(updated.Cards) != 1 || !proto.Equal(stored, updated.Cards[0]) || stored.EvolutionLevel != 1 || stored.SkillId4 == "" {
			t.Fatalf("incorrect awakened card state for %s: %v", id, err)
		}
	}
	assertAwakened(result.Rewards, result.CommonResponse.UpdatedData, cardID)
	if findTestGachaRewardResult(result.Rewards, penum.ResourceType_ResourceType_Costume, "cos-mei-link-00") == nil {
		t.Fatal("shop reward omitted the awakening costume")
	}
	gift := newTestGift(penum.ResourceType_ResourceType_Card, "card-kkr-05-link-00", 2)
	if err := opuser.UpsertUserGift(ctx, suid, gift); err != nil {
		t.Fatal(err)
	}
	received := receiveTestGifts(t, gift.GiftId)
	assertAwakened(received.Results, received.CommonResponse.UpdatedData, gift.ResourceId)

	// Exchange/Execute scales a one-copy reward by the purchase count.
	const boothCard = "card-kan-05-link-00"
	offer := &papi.ExchangeItem{Id: "test-kizuna-exchange", RequiredResourceAmount: 1, RewardId: "rd_auto;card;" + boothCard + ";1"}
	if err := opsolis.UpsertExchangeBooth(ctx, &papi.ExchangeBooth{
		Id: "test-kizuna-booth", RequiredResourceType: penum.ResourceType_ResourceType_Item, RequiredResourceId: "item-gacha_medal",
		Exchanges: []*papi.ExchangeItem{offer},
	}); err != nil {
		t.Fatal(err)
	}
	setCardTrainingItem(t, "item-gacha_medal", 2)
	exchanged := profileCall(t, papi.NewExchangeClient(testConfig.GrpcConn).Execute, &papi.ExchangeExecuteRequest{ExchangeId: offer.Id, Count: 2})
	assertAwakened(exchanged.Results, exchanged.CommonResponse.UpdatedData, boothCard)
}

func TestKizunaDrawAndRankUpScenario(t *testing.T) {
	const banner = "gacha-lm-set-bloom-25-1107"
	const cardID = "card-suz-05-link-00"
	ctx := t.Context()
	setupTestUser(t)
	backupMakinoCatalogCollections(t, sname.GachaCatalog, sname.GachaRules)
	if err := opsolis.UpsertGachaCatalog(ctx, &smodel.GachaCatalog{GachaIds: []string{banner}, IgnoreOfficialDates: true}); err != nil {
		t.Fatal(err)
	}
	// Use this banner's single master CardReward as its test pool so both
	// acquisition and awakening run through Draw without a random dependency.
	rules, err := opsolis.FindGachaRules(ctx)
	if err != nil {
		t.Fatal(err)
	}
	rules.GuaranteedRarityGachas = append(rules.GuaranteedRarityGachas, smodel.GachaRarityPool{ID: banner, MinimumRarity: 5, UseMasterCardRewards: true})
	if err := opsolis.UpsertGachaRules(ctx, rules); err != nil {
		t.Fatal(err)
	}
	setDiamondTestBalance(t, 900, 0)
	draw := papi.NewGachaClient(testConfig.GrpcConn).Draw
	for copyNumber := 1; copyNumber <= 3; copyNumber++ {
		result := profileCall(t, draw, &papi.GachaDrawRequest{GachaButtonId: "btn-01-" + banner, ExecCount: 1})
		primary := findTestGachaRewardResult(result.RewardResults, penum.ResourceType_ResourceType_Card, cardID)
		cards := result.CommonResponse.UpdatedData.Cards
		if primary == nil || len(cards) != 1 || cards[0].CardId != cardID || primary.IsNew != (copyNumber == 1) {
			t.Fatalf("unexpected card acquisition on copy %d", copyNumber)
		}
		card := cards[0]
		if copyNumber == 1 {
			if card.EvolutionLevel != 0 || card.SkillId4 != "" || card.RarityTotalExp != 110 {
				t.Fatalf("first copy has unexpected progression: %v", card)
			}
		} else if card.EvolutionLevel != 1 || card.EvolutionLevelTotalExp != 100 || card.SkillId4 != "sk-suz-05-link-00-4" || card.BaseSkillId4 != card.SkillId4 {
			t.Fatalf("copy %d did not retain the awakened skill: %v", copyNumber, card)
		}
		outfit := findTestGachaRewardResult(result.RewardResults, penum.ResourceType_ResourceType_Costume, "cos-mei-link-00")
		hair := findTestGachaRewardResult(result.RewardResults, penum.ResourceType_ResourceType_Hair, "hair-mei-link-00")
		if (outfit != nil) != (copyNumber == 2) || (hair != nil) != (copyNumber == 2) || (primary.IncreasedAfterEvolutionLevel == 1) != (copyNumber == 2) {
			t.Fatalf("unexpected awakening rewards on copy %d", copyNumber)
		}
		wantToys := 2
		if copyNumber == 3 {
			wantToys = 0
		}
		if len(primary.AdditionalGifts) != wantToys {
			t.Fatalf("copy %d reported %d showcase gifts, want %d", copyNumber, len(primary.AdditionalGifts), wantToys)
		}
	}
	gifts, err := opuser.FindAllUserGifts(ctx, testConfig.TestUserSuid)
	if err != nil {
		t.Fatal(err)
	}
	toys := map[string]int64{}
	for _, gift := range gifts {
		if gift.ResourceType == penum.ResourceType_ResourceType_ShowcaseToy {
			toys[gift.ResourceId] += gift.Amount
		}
	}
	for _, prefix := range []string{"toy-goods-chracrylicbord_", "toy-goods-chracrylicsd_"} {
		if toys[prefix+cardID] != 2 {
			t.Fatalf("unexpected gift quantity for %s%s: %d", prefix, cardID, toys[prefix+cardID])
		}
	}

	client := papi.NewCardClient(testConfig.GrpcConn)
	rank := &papi.CardRankUpRequest{CardId: cardID, Rank: 1}
	profileReject(t, codes.PermissionDenied, client.RankUp, rank)
	user, err := opuser.FindUser(ctx, testConfig.TestUserSuid)
	if err != nil {
		t.Fatal(err)
	}
	user.ManagerLevel = 300
	if err := opuser.UpsertUser(ctx, testConfig.TestUserSuid, user); err != nil {
		t.Fatal(err)
	}
	setCardTrainingItem(t, "item-card_limit_break", 1210)
	setCardTrainingItem(t, "item-card_enhance", 100_000_000_000)
	profileCall(t, client.LimitBreak, &papi.CardLimitBreakRequest{CardId: cardID, Rarity: 10})
	card := profileCall(t, client.Enhance, &papi.CardEnhanceRequest{CardId: cardID, Level: 200}).CommonResponse.UpdatedData.Cards[0]
	setCardTrainingItem(t, "item-card_rank", 24)
	profileReject(t, codes.FailedPrecondition, client.RankUp, rank)
	setCardTrainingItem(t, "item-card_rank", 950)
	profileReject(t, codes.FailedPrecondition, client.RankUp, &papi.CardRankUpRequest{CardId: cardID, Rank: 2})
	for rank.Rank = 1; rank.Rank <= 15; rank.Rank++ {
		master, err := opmaster.FindCardRank(ctx, rank.Rank)
		if err != nil {
			t.Fatal(err)
		}
		updated := profileCall(t, client.RankUp, rank).CommonResponse.UpdatedData
		card.Rank, card.RankTotalExp = rank.Rank, master.RequiredExp
		if len(updated.Cards) != 1 || !proto.Equal(updated.Cards[0], card) || len(updated.Items) != 1 || updated.Items[0].Amount != 950-int64(master.RequiredExp) {
			t.Fatalf("incorrect rank %d cost or card state", rank.Rank)
		}
		profileReject(t, codes.FailedPrecondition, client.RankUp, rank)
		level := int32(200) + master.LevelLimitUpAmount
		card = profileCall(t, client.Enhance, &papi.CardEnhanceRequest{CardId: cardID, Level: level}).CommonResponse.UpdatedData.Cards[0]
	}
	profileReject(t, codes.NotFound, client.RankUp, rank)
	stored, err := opuser.FindUserCard(ctx, testConfig.TestUserSuid, cardID)
	if err != nil || !proto.Equal(stored, card) || card.Level != 230 || card.RankTotalExp != 950 {
		t.Fatalf("maximum-rank card did not persist: %v", err)
	}
}
