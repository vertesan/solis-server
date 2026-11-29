package opuser

import (
	"context"
	"math"
	"time"

	"github.com/vertesan/solis-server/internal/db/internal/depot"
	"github.com/vertesan/solis-server/internal/db/model/user/umodel"
	"github.com/vertesan/solis-server/internal/db/model/user/uname"
	"github.com/vertesan/solis-server/internal/makino/competition"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

func battleFind[T any](ctx context.Context, col, id string) (*T, error) {
	var row T
	if err := depot.User.Collection(col).FindOne(ctx, bson.M{"_id": id}).Decode(&row); err != nil {
		return nil, err
	}
	return &row, nil
}
func battleList[T any](ctx context.Context, col string, filter bson.M, sort bson.D, limit int64) ([]*T, error) {
	cur, err := depot.User.Collection(col).Find(ctx, filter, options.Find().SetSort(sort).SetLimit(limit))
	if err != nil {
		return nil, err
	}
	var rows []*T
	if err := cur.All(ctx, &rows); err != nil {
		return nil, err
	}
	return rows, nil
}
func battleSave(ctx context.Context, col, id string, row any) error {
	_, err := depot.User.Collection(col).ReplaceOne(ctx, bson.M{"_id": id}, row, options.Replace().SetUpsert(true))
	return err
}

var competitiveOrder = bson.D{{Key: "point", Value: -1}, {Key: "SUID", Value: 1}}

func battleRank(ctx context.Context, col string, member *umodel.BattleMember) (int32, error) {
	f := bson.M{"season": member.Season, "division": member.Division, "$or": bson.A{bson.M{"point": bson.M{"$gt": member.Point}}, bson.M{"point": member.Point, "SUID": bson.M{"$lt": member.SUID}}}}
	if col == uname.UserLeagueSeason {
		f["joined"] = true
	}
	n, err := depot.User.Collection(col).CountDocuments(ctx, f)
	return int32(min(n+1, math.MaxInt32)), err
}
func FindPvpSeason(ctx context.Context, season, suid string) (*umodel.PvpSeason, error) {
	return battleFind[umodel.PvpSeason](ctx, uname.UserPvpSeason, season+"/"+suid)
}
func SavePvpSeason(ctx context.Context, row *umodel.PvpSeason) error {
	return battleSave(ctx, uname.UserPvpSeason, row.ID, row)
}
func PvpRank(ctx context.Context, row *umodel.PvpSeason) (int32, error) {
	return battleRank(ctx, uname.UserPvpSeason, &row.BattleMember)
}
func ListPvpRanking(ctx context.Context, row *umodel.PvpSeason) ([]*umodel.PvpSeason, error) {
	return battleList[umodel.PvpSeason](ctx, uname.UserPvpSeason, bson.M{"season": row.Season, "division": row.Division}, competitiveOrder, 100)
}

// Index range scans on either side of the caller avoid random collection sorts
// and return a bounded list even when many users start the season tied.
func ListPvpOpponents(ctx context.Context, row *umodel.PvpSeason) ([]*umodel.PvpSeason, error) {
	filter := bson.M{"season": row.Season, "division": row.Division, "point": bson.M{"$gte": int64(1)}, "cards.4": bson.M{"$exists": true}, "$or": bson.A{bson.M{"point": bson.M{"$gt": row.Point}}, bson.M{"point": row.Point, "SUID": bson.M{"$lt": row.SUID}}}}
	higher, err := battleList[umodel.PvpSeason](ctx, uname.UserPvpSeason, filter, bson.D{{Key: "point", Value: 1}, {Key: "SUID", Value: -1}}, 15)
	if err != nil {
		return nil, err
	}
	filter["$or"] = bson.A{bson.M{"point": bson.M{"$lt": row.Point}}, bson.M{"point": row.Point, "SUID": bson.M{"$gt": row.SUID}}}
	lower, err := battleList[umodel.PvpSeason](ctx, uname.UserPvpSeason, filter, competitiveOrder, 15)
	if err != nil {
		return nil, err
	}
	for i, j := 0, len(higher)-1; i < j; i, j = i+1, j-1 {
		higher[i], higher[j] = higher[j], higher[i]
	}
	return append(higher, lower...), nil
}

func UnclaimedPvpSeason(ctx context.Context, suid string, now int64) (*umodel.PvpSeason, error) {
	var row umodel.PvpSeason
	err := depot.User.Collection(uname.UserPvpSeason).FindOne(ctx, bson.M{"SUID": suid, "endsAt": bson.M{"$lte": now}, "rewardReceived": bson.M{"$ne": true}, "point": bson.M{"$gt": 0}}, options.FindOne().SetSort(bson.D{{Key: "endsAt", Value: 1}})).Decode(&row)
	return &row, err
}

// ResetDivisionBattle is called inside the division move transaction.
// Closed seasons retain their original competition cohort and reward history.
func ResetDivisionBattle(ctx context.Context, suid, oldDivision string) error {
	now := time.Now().UnixMilli()

	user, err := FindUser(ctx, suid)
	if err != nil {
		return err
	}
	// Retain daily challenge/pass consumption so group changes cannot reset limits.
	if _, err := depot.User.Collection(uname.UserPvpSeason).UpdateMany(ctx, bson.M{"endsAt": bson.M{"$gt": now}, "SUID": suid, "division": oldDivision}, bson.M{"$set": bson.M{"division": user.DivisionId, "point": int64(0)}}); err != nil {
		return err
	}
	l := competition.League(now)
	seasons := bson.M{"$in": bson.A{l.Id, l.NextId}}
	for _, col := range []string{uname.UserLeagueDay, uname.UserLeagueSeason, uname.UserLeagueCardStat} {
		if _, err := depot.User.Collection(col).DeleteMany(ctx, bson.M{"SUID": suid, "season": seasons}); err != nil {
			return err
		}
	}
	if _, err := depot.User.Collection(uname.UserLeagueDeckPosition).DeleteMany(ctx, bson.M{"SUID": suid, "leagueSeasonId": seasons}); err != nil {
		return err
	}
	// Replays are scoped by requesting account and inaccessible after a move.
	_, err = depot.User.Collection(uname.UserLeagueReplay).DeleteMany(ctx, bson.M{"SUID": suid, "season": seasons})
	return err
}

// BattleIdentity holds only the mutable public fields needed by rankings.
// A permanent season can outlive many profile edits. Read the current names in
// one indexed batch, independently of stored battle scores and team snapshots.
type BattleIdentity struct {
	SUID         string `bson:"SUID"`
	Name         string `bson:"name"`
	ManagerLevel int32  `bson:"managerLevel"`
	Emblem       string `bson:"emblemId"`
}

func BattleIdentities(ctx context.Context, ids []string) (map[string]BattleIdentity, error) {
	result := map[string]BattleIdentity{}
	if len(ids) == 0 {
		return result, nil
	}
	cursor, err := depot.User.Collection(uname.User).Find(ctx, bson.M{"SUID": bson.M{"$in": ids}}, options.Find().SetProjection(bson.M{"_id": 0, "SUID": 1, "name": 1, "managerLevel": 1, "emblemId": 1}).SetLimit(int64(len(ids))))
	if err != nil {
		return nil, err
	}
	var rows []BattleIdentity
	if err := cursor.All(ctx, &rows); err != nil {
		return nil, err
	}
	for _, r := range rows {
		result[r.SUID] = r
	}
	return result, nil
}
