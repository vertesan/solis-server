package db

import (
	"context"
	"errors"

	"github.com/vertesan/solis-server/internal/db/internal/update"
	"github.com/vertesan/solis-server/internal/makino/masterdata"
)

// CheckMasterDataUpdate synchronizes master data with the configured official
// manifest. It is a startup operation: callers must have connected MongoDB and
// must not serve gameplay requests until it finishes.
func CheckMasterDataUpdate(ctx context.Context) (retErr error) {
	owner, err := masterdata.AcquireOwnership()
	if err != nil {
		return err
	}
	defer func() { retErr = errors.Join(retErr, owner.Close()) }()
	if err := owner.Recover(ctx); err != nil {
		return err
	}
	return update.MasterDataUpdateCheck(ctx, owner)
}
