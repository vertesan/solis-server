package migration

import (
	"context"

	"github.com/vertesan/solis-server/internal/db/model/solis/smodel"
	"github.com/vertesan/solis-server/internal/db/store/opsolis"
	"github.com/vertesan/solis-server/internal/makino/competition"
	"github.com/vertesan/solis-server/internal/proto/papi"
)

// No PvpQuest or PvpSeason pack exists in Master/Get: clients learn these
// descriptors from the battle APIs. The song, stage and chart are official.
func seedPermanentPvp(ctx context.Context) error {
	// A representable far-future date lets ordinary client date comparisons
	// handle this permanent battle without adding a private protocol sentinel.
	const end int64 = 253370732399000 // calendar year 9998
	return opsolis.InsertPvpBattleIfAbsent(ctx, &smodel.PvpBattle{ID: smodel.PermanentPvpID, Permanent: true,
		Season: &papi.PvpSeasonInfo{Id: smodel.PermanentPvpID, Name: "常設VENUSバトル", StartTime: 1, EndTime: end, AggregateEndTime: end, ChallengeCount: 3},
		Quest:  competition.Catalog.PvpQuest, Rewards: competition.Catalog.PvpRewards})
}
