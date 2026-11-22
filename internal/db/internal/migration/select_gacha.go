package migration

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/vertesan/solis-server/internal/db/internal/depot"
	"github.com/vertesan/solis-server/internal/db/model/master/mname"
	"github.com/vertesan/solis-server/internal/db/model/solis/smodel"
	"github.com/vertesan/solis-server/internal/db/model/solis/sname"
	"github.com/vertesan/solis-server/internal/db/store/opmaster"
	"github.com/vertesan/solis-server/internal/makino/masterdata"
	"github.com/vertesan/solis-server/internal/proto/penum"
	"github.com/vertesan/solis-server/internal/proto/pmaster"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"google.golang.org/protobuf/proto"
)

func seedSelectGacha(ctx context.Context, owner *masterdata.Ownership) error {
	const id = smodel.PermanentSelectGachaID
	// Partial master installations can omit the gacha feature altogether.
	err := depot.Solis.Collection(sname.MasterTagPack).FindOne(ctx, bson.M{"type": mname.Gacha}).Err()
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil
	}
	if err != nil {
		return err
	}
	var seed struct {
		Name, Description string
		AssetSource       string `yaml:"assetSource"`
		Buttons           []struct{ ID, Source string }
	}
	if err := unmarshalMigrationYAML("initdata/select_gacha.yaml", &seed); err != nil {
		return err
	}
	rows := make(map[string][]proto.Message)
	gacha, err := opmaster.FindGacha(ctx, id)
	if errors.Is(err, mongo.ErrNoDocuments) {
		source, err := opmaster.FindGacha(ctx, seed.AssetSource)
		if err != nil {
			return fmt.Errorf("read select banner %s: %w", seed.AssetSource, err)
		}
		cards, err := opmaster.FindAllCards(ctx)
		if err != nil {
			return err
		}
		gacha = &pmaster.Gacha{
			Id: id, Name: seed.Name, Description: seed.Description,
			GachaType: penum.GachaType_GachaType_Normal, SelectPickupAmount: 5,
			AssetId: source.AssetId, BannerAssetId: source.BannerAssetId, AppealAssetId: source.AppealAssetId,
			MovieAssetId: source.MovieAssetId, ScreenAssetId: source.ScreenAssetId, BgmAssetId: source.BgmAssetId,
			Order: source.Order,
		}
		for _, card := range cards {
			if card.InitialRarity == 5 {
				gacha.SelectCardIds = append(gacha.SelectCardIds, card.Id)
			}
		}
		if len(gacha.SelectCardIds) < int(gacha.SelectPickupAmount) {
			return errors.New("master needs at least five initial-rarity-5 cards")
		}
		slices.Sort(gacha.SelectCardIds)
		for _, button := range seed.Buttons {
			gacha.ButtonIds = append(gacha.ButtonIds, button.ID)
		}
		rows[mname.Gacha] = []proto.Message{gacha}
	} else if err != nil {
		return err
	}
	// Reuse any button records already present when level 1 runs.
	for _, button := range seed.Buttons {
		if !slices.Contains(gacha.ButtonIds, button.ID) {
			continue
		}
		existing, err := opmaster.FindGachaButton(ctx, button.ID)
		if err == nil {
			if existing.GachaId != id {
				return fmt.Errorf("reserved button %s already belongs to %s", button.ID, existing.GachaId)
			}
			continue
		}
		if !errors.Is(err, mongo.ErrNoDocuments) {
			return err
		}
		source, err := opmaster.FindGachaButton(ctx, button.Source)
		if err != nil {
			return fmt.Errorf("read diamond button %s: %w", button.Source, err)
		}
		if _, err := opmaster.FindConsumption(ctx, source.ConsumptionId); err != nil {
			return fmt.Errorf("read draw cost %s: %w", source.ConsumptionId, err)
		}
		rows[mname.GachaButton] = append(rows[mname.GachaButton], &pmaster.GachaButton{
			Id: button.ID, GachaId: id, Name: source.Name, Description: source.Description,
			ConsumptionId: source.ConsumptionId, DrawCount: source.DrawCount, IsAnimation: source.IsAnimation, Order: source.Order,
		})
	}
	if len(rows) != 0 {
		if err := owner.AppendMasterRows(ctx, rows); err != nil {
			return err
		}
	}
	// A retry after publication only repairs the rotation. Preserve other IDs
	// and both administrator-configured rotation flags.
	result, err := depot.Solis.Collection(sname.GachaCatalog).UpdateOne(ctx, bson.M{}, bson.M{"$addToSet": bson.M{"gachaIds": id}})
	if err == nil && result.MatchedCount == 0 {
		return errors.New("ongoing gacha catalog is missing")
	}
	return err
}
