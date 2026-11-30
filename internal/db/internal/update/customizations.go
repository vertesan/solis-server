package update

import (
	"context"
	"fmt"

	"github.com/vertesan/solis-server/internal/db/model/master/mname"
	"github.com/vertesan/solis-server/internal/db/model/solis/smodel"
	"github.com/vertesan/solis-server/internal/db/store/opmaster"
	"github.com/vertesan/solis-server/internal/db/store/opsolis"
	"github.com/vertesan/solis-server/internal/makino/masterdata"
	"github.com/vertesan/solis-server/internal/proto/ptransaction"
)

// The official transaction already committed the new source rows and original
// manifest. Publish only to the active master, under the same startup ownership.
func applyOfficialCustomizations(ctx context.Context, owner *masterdata.Ownership, official *ptransaction.MasterTag) error {
	for _, pack := range official.MasterTagPacks {
		var request *masterdata.ImportRequest
		var err error
		switch pack.Type {
		case mname.FunctionLock:
			request, err = masterdata.PrepareRouletteLock(ctx)
		case mname.Gacha:
			request, err = prepareSelectGachas(ctx)
		default:
			continue
		}
		if err != nil {
			return fmt.Errorf("prepare %s customization: %w", pack.Type, err)
		}
		if request != nil {
			if _, err := owner.Publish(ctx, *request); err != nil {
				return fmt.Errorf("publish %s customization: %w", pack.Type, err)
			}
		}
	}
	return opsolis.CompleteMasterCustomizations(ctx, official.Version)
}

func prepareSelectGachas(ctx context.Context) (*masterdata.ImportRequest, error) {
	// All banner, button, exchange and currency rows publish in one transaction.
	// A retry may already have committed them before the next step failed.
	pools, err := opmaster.FindPermanentSelectPools(ctx)
	if err != nil || len(pools) == len(smodel.PermanentSelectGachaIDs()) {
		return nil, err
	}
	rows, err := buildSelectGachaRows(ctx)
	if err != nil {
		return nil, err
	}
	return masterdata.PrepareMasterRows(ctx, rows, nil)
}
