package migration

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/vertesan/solis-server/internal/db/model/solis/smodel"
	"github.com/vertesan/solis-server/internal/db/store/opsolis"

	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.uber.org/zap"
)

// Keep all pre-release initialization in level1Migration until public release.
const preReleaseMigrationLevel int32 = 1

// Prepare supplies the server profile and initial catalogs needed before the
// first official master installation. The migration marker is committed in Finish.
func Prepare(ctx context.Context) (int32, error) {
	var migrationFlag int32
	migration, err := opsolis.FindMigration(ctx)
	if err != nil {
		if !errors.Is(err, mongo.ErrNoDocuments) {
			return 0, err
		}
	} else {
		migrationFlag = migration.Migration
	}

	if migrationFlag < preReleaseMigrationLevel {
		zap.L().Info("initializing database at migration level 1")
		if err := seedLevel1Catalogs(ctx); err != nil {
			return 0, fmt.Errorf("initialize database: %w", err)
		}
	}

	return migrationFlag, nil
}

func Finish(ctx context.Context, migrationFlag int32) error {
	if migrationFlag < preReleaseMigrationLevel {
		if err := level1Migration(ctx); err != nil {
			return fmt.Errorf("initialize database: %w", err)
		}
		zap.L().Info("database initialization completed")
		return nil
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
