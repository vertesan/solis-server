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
	// 2099-12-31 23:59:59 JST fits the client’s remaining-days display.
	const end int64 = 4_102_412_399_000
	return opsolis.InsertPvpBattleIfAbsent(ctx, &smodel.PvpBattle{ID: smodel.PermanentPvpID, Permanent: true,
		Season: &papi.PvpSeasonInfo{Id: smodel.PermanentPvpID, Name: "常設VENUSバトル", StartTime: 1, EndTime: end, AggregateEndTime: end, ChallengeCount: 3},
		Quest:  competition.Catalog.PvpQuest, Rewards: competition.Catalog.PvpRewards})
}
