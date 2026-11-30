package migration

import (
	"context"
	"slices"

	"github.com/vertesan/solis-server/internal/db/internal/depot"
	"github.com/vertesan/solis-server/internal/db/model/solis/smodel"
	"github.com/vertesan/solis-server/internal/db/model/user/uname"
	"github.com/vertesan/solis-server/internal/db/store/opmaster"
	"github.com/vertesan/solis-server/internal/db/store/opsolis"
	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"github.com/vertesan/solis-server/internal/db/transaction"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

func finishCatalogSplit(ctx context.Context) error {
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
		add()
		if slices.Equal(next, catalog.GachaIds) {
			return nil, nil
		}
		catalog.GachaIds = next
		return nil, opsolis.UpsertGachaCatalog(ctx, catalog)
	})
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
