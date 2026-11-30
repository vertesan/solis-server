package update

import (
	"context"
	_ "embed"
	"fmt"
	"slices"

	"github.com/vertesan/solis-server/internal/db/model/master/mname"
	"github.com/vertesan/solis-server/internal/db/model/solis/smodel"
	"github.com/vertesan/solis-server/internal/db/store/opmaster"
	"github.com/vertesan/solis-server/internal/makino/masterdata"
	"github.com/vertesan/solis-server/internal/proto/penum"
	"github.com/vertesan/solis-server/internal/proto/pmaster"
	"go.yaml.in/yaml/v3"
)

//go:embed select_gacha.yaml
var selectGachaYAML []byte

type selectGachaTemplate struct {
	Name, Description string
	AssetSource       string `yaml:"assetSource"`
}

// Generate the three banners from the newly installed official card and artwork
// tables. Their shared currency and per-card exchange IDs are stable across releases.
func buildSelectGachaRows(ctx context.Context) (map[string][]masterdata.IdentifiedMasterRow, error) {
	var config struct {
		Order         int32
		ButtonSources []string `yaml:"buttonSources"`
		Banners       map[string]selectGachaTemplate
	}
	if err := yaml.Unmarshal(selectGachaYAML, &config); err != nil {
		return nil, err
	}
	ids := smodel.PermanentSelectGachaIDs()
	characters, err := opmaster.FindAllCharacters(ctx)
	if err != nil {
		return nil, err
	}
	bannerByCharacter := make(map[string]string, len(characters))
	for _, character := range characters {
		bannerByCharacter[character.Id] = smodel.PermanentSelectGachaForGroup(character.CharacterGroupId)
	}
	cards, err := opmaster.FindAllCards(ctx)
	if err != nil {
		return nil, err
	}
	pools := make(map[string][]string, len(ids))
	for _, card := range cards {
		if card.InitialRarity != 5 {
			continue
		}
		banner := bannerByCharacter[card.CharacterId]
		if banner == "" {
			return nil, fmt.Errorf("cannot group card %s: unknown character %s", card.Id, card.CharacterId)
		}
		pools[banner] = append(pools[banner], card.Id)
	}
	drawCounts := []int32{1, 10}
	if len(config.ButtonSources) != len(drawCounts) {
		return nil, fmt.Errorf("both single and ten draw buttons are required")
	}
	var buttons []*pmaster.GachaButton
	for i, sourceID := range config.ButtonSources {
		source, err := opmaster.FindGachaButton(ctx, sourceID)
		if err != nil {
			return nil, fmt.Errorf("read diamond draw button %s: %w", sourceID, err)
		}
		if source.DrawCount != drawCounts[i] || source.ConsumptionId == "" {
			return nil, fmt.Errorf("unexpected diamond draw button %s", sourceID)
		}
		if _, err := opmaster.FindConsumption(ctx, source.ConsumptionId); err != nil {
			return nil, fmt.Errorf("read diamond draw cost %s: %w", source.ConsumptionId, err)
		}
		buttons = append(buttons, source)
	}
	rows := make(map[string][]masterdata.IdentifiedMasterRow)
	rows[mname.Item] = []masterdata.IdentifiedMasterRow{&pmaster.Item{
		Id: smodel.PermanentSelectPointID, Name: "セレクトガチャPt", AssetId: "gacha-point",
		Description: "200Ptで各セレクトガチャの交換一覧から好きな★5アイドル1人と交換できます。",
		Type:        penum.ItemType_ItemType_GachaPoint, Value: 1, Order: 140,
	}}
	for i, id := range ids {
		pool := pools[id]
		if len(pool) < 5 {
			return nil, fmt.Errorf("%s needs five eligible ★5 cards, found %d", id, len(pool))
		}
		slices.Sort(pool)
		spec := config.Banners[id]
		art, err := opmaster.FindGacha(ctx, spec.AssetSource)
		if err != nil {
			return nil, fmt.Errorf("read artwork source %s for %s: %w", spec.AssetSource, id, err)
		}
		if art.AssetId == "" || art.BannerAssetId == "" {
			return nil, fmt.Errorf("incomplete select banner artwork on %s", spec.AssetSource)
		}
		gacha := &pmaster.Gacha{
			Id: id, Name: spec.Name, Description: spec.Description, Order: config.Order + int32(i),
			GachaType: penum.GachaType_GachaType_Normal, SelectPickupAmount: 5, SelectCardIds: pool,
			ExchangeResourceType: penum.ResourceType_ResourceType_Item, ExchangeResourceId: smodel.PermanentSelectPointID,
			AssetId: art.AssetId, BannerAssetId: art.BannerAssetId, AppealAssetId: art.AppealAssetId,
			MovieAssetId: art.MovieAssetId, ScreenAssetId: art.ScreenAssetId, BgmAssetId: art.BgmAssetId,
		}
		for _, source := range buttons {
			buttonID := smodel.PermanentSelectButtonID(id, source.DrawCount)
			gacha.ButtonIds = append(gacha.ButtonIds, buttonID)
			rows[mname.GachaButton] = append(rows[mname.GachaButton], &pmaster.GachaButton{
				Id: buttonID, GachaId: id, Name: source.Name, Description: source.Description,
				ConsumptionId: source.ConsumptionId, DrawCount: source.DrawCount, IsAnimation: source.IsAnimation, Order: source.Order,
			})
		}
		for j, cardID := range pool {
			exchangeID := smodel.PermanentSelectExchangeID(cardID)
			gacha.ExchangeIds = append(gacha.ExchangeIds, exchangeID)
			rows[mname.GachaExchange] = append(rows[mname.GachaExchange], &pmaster.GachaExchange{
				Id: exchangeID, GachaId: id, RewardId: "rd_auto;card;" + cardID + ";1", RequiredResourceAmount: 200, Order: int32(j + 1),
			})
		}
		rows[mname.Gacha] = append(rows[mname.Gacha], gacha)
	}
	return rows, nil
}
