package migration

import (
	"context"
	"fmt"
	"github.com/vertesan/solis-server/internal/db/internal/depot"
	"github.com/vertesan/solis-server/internal/db/model/solis/sname"
	"github.com/vertesan/solis-server/internal/db/model/user/uname"
	"github.com/vertesan/solis-server/internal/db/store/opsolis"
	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"strings"
)

func rankedIndex(fields ...string) mongo.IndexModel {
	keys := bson.D{}
	for _, f := range fields {
		v := 1
		if strings.HasPrefix(f, "-") {
			v = -1
			f = f[1:]
		}
		keys = append(keys, bson.E{Key: f, Value: v})
	}
	return mongo.IndexModel{Keys: keys}
}
func ensureMultiplayerIndexes(ctx context.Context) error {
	if err := opuser.EnsureLeaderboardIndexes(ctx); err != nil {
		return err
	}
	if err := opuser.EnsureSocialIndexes(ctx); err != nil {
		return err
	}
	if err := opsolis.EnsureGvgIndexes(ctx); err != nil {
		return err
	}
	if err := opsolis.EnsureForumIndexes(ctx); err != nil {
		return err
	}
	ttl := rankedIndex("expiresAt")
	ttl.Options = options.Index().SetExpireAfterSeconds(0)
	unique := rankedIndex("SUID", "season")
	unique.Options = options.Index().SetUnique(true)
	score := rankedIndex("season", "division", "-point", "SUID")
	indexes := map[string][]mongo.IndexModel{
		uname.User:               {rankedIndex("divisionId", "guildId", "managerLevel", "SUID"), rankedIndex("divisionId", "managerLevel"), rankedIndex("divisionId", "guildId", "lastLoginTime")},
		uname.UserGvgSeason:      {unique, rankedIndex("season", "divisionId", "guildId", "ranked", "-totalPoint", "SUID"), rankedIndex("SUID", "settled", "season")},
		uname.UserPvpSeason:      {score, rankedIndex("SUID", "season"), ttl},
		uname.UserLeagueSeason:   {rankedIndex("season", "division", "joined", "-point", "SUID"), rankedIndex("SUID", "season"), ttl},
		uname.UserLeagueDay:      {rankedIndex("season", "division", "date", "ready", "-point", "SUID"), rankedIndex("SUID", "season", "-date"), rankedIndex("ready", "settled", "date", "_id"), rankedIndex("season", "division", "ready", "settled", "date"), ttl},
		uname.UserLeagueReplay:   {rankedIndex("SUID"), rankedIndex("opponentSUID"), ttl},
		uname.UserLeagueCardStat: {rankedIndex("season", "division", "-highest", "SUID", "cardId"), rankedIndex("season", "division", "-rate", "SUID", "cardId"), rankedIndex("season", "division", "-mvp", "SUID", "cardId"), rankedIndex("SUID"), ttl},
	}
	for name, idx := range indexes {
		if _, err := depot.User.Collection(name).Indexes().CreateMany(ctx, idx); err != nil {
			return fmt.Errorf("multiplayer indexes %s: %w", name, err)
		}
	}
	if _, err := depot.Solis.Collection(sname.PvpBattleCatalog).Indexes().CreateOne(ctx, rankedIndex("permanent", "-season.startTime", "_id")); err != nil {
		return err
	}
	_, err := depot.Solis.Collection(opsolis.HierarchyFirstCollection).Indexes().CreateMany(ctx, []mongo.IndexModel{rankedIndex("division"), rankedIndex("SUID")})
	return err
}
