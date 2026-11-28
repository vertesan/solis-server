package division

import (
	"context"
	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"github.com/vertesan/solis-server/internal/db/transaction"

	"github.com/vertesan/solis-server/internal/db/store/opsolis"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/server/rpc/servers/internal/viber"
)

// List returns the live server-instance roster. Division master data defines
// ranks/names, while membership and aggregate levels are mutable server state.
func (s *DivisionServer) List(ctx context.Context, _ *papi.Empty) (*papi.DivisionListResponse, error) {
	return transaction.ReadSnapshot(ctx, func(ctx context.Context) (*papi.DivisionListResponse, error) {
		divisions, err := opsolis.FindAllDivisions(ctx)
		if err != nil {
			return nil, err
		}
		if err := opuser.DivisionAverageLevels(ctx, divisions); err != nil {
			return nil, err
		}
		return &papi.DivisionListResponse{
			Divisions:      divisions,
			CommonResponse: viber.NewCommonResponse(nil),
		}, nil

	})
}
