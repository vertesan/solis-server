package migration

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/vertesan/solis-server/internal/db/internal/update"
	"github.com/vertesan/solis-server/internal/db/model/solis/smodel"
	"github.com/vertesan/solis-server/internal/db/store/opsolis"
	"github.com/vertesan/solis-server/internal/makino/masterdata"

	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.uber.org/zap"
)

// Keep all pre-release initialization in level1Migration until public release.
const preReleaseMigrationLevel int32 = 1

// MigrationCheck initializes the single pre-release schema level and maintains runtime indexes.
func MigrationCheck(ctx context.Context, owner *masterdata.Ownership) error {
	var migrationFlag int32
	migration, err := opsolis.FindMigration(ctx)
	if err != nil {
		if !errors.Is(err, mongo.ErrNoDocuments) {
			return err
		}
	} else {
		migrationFlag = migration.Migration
	}

	if migrationFlag < preReleaseMigrationLevel {
		zap.L().Info("initializing database at migration level 1")
		if err := level1Migration(ctx, owner); err != nil {
			return fmt.Errorf("initialize database: %w", err)
		}
		zap.L().Info("database initialization completed")
		return nil
	}

	if err := update.DataUpdateCheck(); err != nil {
		return err
	}
	if err := enforceRouletteHidden(ctx, owner); err != nil {
		return fmt.Errorf("disable Roulette in active master: %w", err)
	}
	seedCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := ensureManagedCatalogs(seedCtx); err != nil {
		return fmt.Errorf("initialize managed catalogs: %w", err)
	}
	if err := ensureRuntimeIndexes(ctx); err != nil {
		return err
	}
	// The project is pre-release. Consolidate previously initialized databases
	// under the same marker without replaying seeds or replacing admin catalogs.
	if migrationFlag != preReleaseMigrationLevel {
		return opsolis.UpsertMigration(ctx, &smodel.Migration{Migration: preReleaseMigrationLevel})
	}
	return nil
}

func ensureRuntimeIndexes(ctx context.Context) error {
	if err := ensureUserAuthIndexes(ctx); err != nil {
		return err
	}
	if err := ensureUserIndexes(ctx); err != nil {
		return fmt.Errorf("ensure user indexes: %w", err)
	}
	return ensureMultiplayerIndexes(ctx)
}
