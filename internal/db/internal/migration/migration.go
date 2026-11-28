package migration

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/vertesan/solis-server/internal/db/internal/update"
	"github.com/vertesan/solis-server/internal/db/model/solis/smodel"
	"github.com/vertesan/solis-server/internal/db/store/opsolis"
	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"github.com/vertesan/solis-server/internal/makino/masterdata"

	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.uber.org/zap"
)

// Check if this is the first startup, and potential future database migration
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

	if migrationFlag < 1 {
		zap.L().Info("looks like this is the first startup, initializing database...")
		if err := level1Migration(ctx, owner); err != nil {
			return fmt.Errorf("failed database migration level 1: %w", err)
		}
		zap.L().Info("database initialization completed")
	} else if err := update.DataUpdateCheck(); err != nil {
		return err
	}

	// Existing level-1 installations receive only missing managed catalogs,
	// never a replay of the initial shop/notice data or an additional level.
	seedCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	err = ensureManagedCatalogs(seedCtx)
	cancel()
	if err != nil {
		return fmt.Errorf("failed initializing managed catalogs: %w", err)
	}

	// Index definitions evolve independently from one-time seed data. Ensure
	// them on every startup so existing installations receive new user-state
	// identity constraints without replaying destructive initialization.
	if err := ensureUserAuthIndexes(ctx); err != nil {
		return err
	}
	if err := ensureUserIndexes(ctx); err != nil {
		return fmt.Errorf("failed to ensure user indexes: %w", err)
	}

	if err := ensureMultiplayerIndexes(ctx); err != nil {
		return err
	}
	if migrationFlag < 3 {
		if err := opuser.BackfillLeaderboards(ctx); err != nil {
			return fmt.Errorf("backfill division leaderboards: %w", err)
		}
		if err := backfillHierarchyFirsts(ctx); err != nil {
			return fmt.Errorf("initialize division achievements: %w", err)
		}
		if err := opsolis.UpsertMigration(ctx, &smodel.Migration{Migration: 3}); err != nil {
			return err
		}
	}
	if migrationFlag < 4 {
		if migrationFlag >= 1 {
			if err := migrateCatalogSplit(ctx, owner, false); err != nil {
				return fmt.Errorf("migrate split select gachas: %w", err)
			}
		}
		if err := opsolis.UpsertMigration(ctx, &smodel.Migration{Migration: 4}); err != nil {
			return err
		}
	}

	return nil
}
