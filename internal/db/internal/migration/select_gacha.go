package migration

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/vertesan/solis-server/internal/db/internal/depot"
	"github.com/vertesan/solis-server/internal/db/model/master/mname"
	"github.com/vertesan/solis-server/internal/db/model/solis/smodel"
	"github.com/vertesan/solis-server/internal/db/model/solis/sname"
	"github.com/vertesan/solis-server/internal/db/model/user/uname"
	"github.com/vertesan/solis-server/internal/db/store/opmaster"
	"github.com/vertesan/solis-server/internal/db/store/opsolis"
	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"github.com/vertesan/solis-server/internal/db/transaction"
	"github.com/vertesan/solis-server/internal/makino/masterdata"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// New installs get all three banners. An upgrade splits the combined banner only
// if it still exists. A restart after a published job can finish the rotation
// and player-state migration without generating new files.
func prepareCatalogSplit(ctx context.Context, fresh bool) (*masterdata.ImportRequest, error) {
	rows := map[string][]masterdata.IdentifiedMasterRow{}
	removals := map[string][]string{}
	legacy, err := opmaster.FindGacha(ctx, smodel.PermanentSelectGachaID)
	if err != nil && !errors.Is(err, mongo.ErrNoDocuments) {
		return nil, err
	}
	if fresh || legacy != nil {
		// Partial master installations may not include the gacha feature.
		err = depot.Solis.Collection(sname.MasterTagPack).FindOne(ctx, bson.M{"type": mname.Gacha}, options.FindOne().SetProjection(bson.M{"_id": 1})).Err()
		if err != nil && !errors.Is(err, mongo.ErrNoDocuments) {
			return nil, err
		}
		if err == nil {
			already, err := opmaster.FindPermanentSelectPools(ctx)
			if err != nil {
				return nil, err
			}
			if legacy != nil || len(already) != len(smodel.PermanentSelectGachaIDs()) {
				rows, err = buildSelectGachaRows(ctx)
				if err != nil {
					return nil, err
				}
				// The balance and its client item definition belong to all three
				// banners. Keep the installed item, including local presentation edits.
				_, err = opmaster.FindItem(ctx, smodel.PermanentSelectPointID)
				if err == nil {
					delete(rows, mname.Item)
				} else if !errors.Is(err, mongo.ErrNoDocuments) {
					return nil, err
				}
			}
		}
	}
	if legacy != nil {
		removals[mname.Gacha] = []string{legacy.Id}
		for _, n := range []int32{1, 10} {
			removals[mname.GachaButton] = append(removals[mname.GachaButton], smodel.PermanentSelectButtonID(legacy.Id, n))
		}
		// Existing per-card exchange IDs are reused. Remove retired reserved
		// offers, e.g. if a customized master no longer lists a card as eligible.
		for _, id := range legacy.ExchangeIds {
			if strings.HasPrefix(id, "solis-exchange-select-") {
				removals[mname.GachaExchange] = append(removals[mname.GachaExchange], id)
			}
		}
	}
	condition, err := disabledRouletteCondition(ctx)
	if err != nil {
		return nil, err
	}
	if condition != nil {
		rows[mname.Condition] = []masterdata.IdentifiedMasterRow{condition}
	}
	if len(rows) == 0 && len(removals) == 0 {
		return nil, nil
	}
	return masterdata.PrepareMasterRows(ctx, rows, removals)
}

func finishCatalogSplit(ctx context.Context, fresh bool) error {
	pools, err := opmaster.FindPermanentSelectPools(ctx)
	if err != nil {
		return err
	}
	if len(pools) > 0 {
		if err := migrateSelectAccounts(ctx, pools); err != nil {
			return err
		}
	}
	return transaction.WithTransaction(ctx, func(ctx context.Context) (any, error) {
		catalog, err := opsolis.FindGachaCatalog(ctx)
		if err != nil {
			return nil, err
		}
		next := make([]string, 0, len(catalog.GachaIds)+len(pools))
		add := func() {
			for _, id := range smodel.PermanentSelectGachaIDs() {
				if _, ok := pools[id]; ok && !slices.Contains(next, id) {
					next = append(next, id)
				}
			}
		}
		for _, id := range catalog.GachaIds {
			if id == smodel.PermanentSelectGachaID {
				add()
				continue
			}
			if !slices.Contains(next, id) {
				next = append(next, id)
			}
		}
		if fresh {
			add()
		}
		if slices.Equal(next, catalog.GachaIds) {
			return nil, nil
		}
		catalog.GachaIds = next
		return nil, opsolis.UpsertGachaCatalog(ctx, catalog)
	})
}

func migrateCatalogSplit(ctx context.Context, owner *masterdata.Ownership, fresh bool) error {
	request, err := prepareCatalogSplit(ctx, fresh)
	if err != nil {
		return err
	}
	if request != nil {
		if _, err := owner.Publish(ctx, *request); err != nil {
			return fmt.Errorf("publish grouped select gachas and home visibility: %w", err)
		}
	}
	return finishCatalogSplit(ctx, fresh)
}

func migrateSelectAccounts(ctx context.Context, pools map[string][]string) error {
	states := depot.User.Collection(uname.UserGachaInfo)
	filter := bson.M{"id": smodel.PermanentSelectGachaID, "selectSplitMigrated": bson.M{"$ne": true}}
	cur, err := states.Find(ctx, filter, options.Find().SetProjection(bson.M{"SUID": 1}).SetBatchSize(64))
	if err != nil {
		return err
	}
	defer cur.Close(ctx)
	for cur.Next(ctx) {
		var owner struct {
			SUID string `bson:"SUID"`
		}
		if err := cur.Decode(&owner); err != nil {
			return err
		}
		err := opuser.MigrateSelectGachaAccount(ctx, owner.SUID, pools)
		if err != nil {
			return err
		}
	}
	return cur.Err()
}
