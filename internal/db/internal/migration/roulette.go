package migration

import (
	"context"

	"github.com/vertesan/solis-server/internal/makino/masterdata"
)

// Run after checking the official master, before the server accepts clients.
// This policy is independent of the one-time data migration marker.
func enforceRouletteHidden(ctx context.Context, owner *masterdata.Ownership) error {
	request, err := masterdata.PrepareRouletteLock(ctx)
	if err != nil || request == nil {
		return err
	}
	_, err = owner.Publish(ctx, *request)
	return err
}
