package opuser

import (
	"cmp"
	"context"
	"errors"
	"github.com/vertesan/solis-server/internal/db/store/opuser/internal/ucommon"
	"github.com/vertesan/solis-server/internal/proto/ptransaction"
	"math"
	"slices"

	"github.com/vertesan/solis-server/internal/db/internal/depot"
	"github.com/vertesan/solis-server/internal/db/model/user/umodel"
	"github.com/vertesan/solis-server/internal/db/model/user/uname"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

func FindGvgSeason(ctx context.Context, suid string, season int64) (*umodel.UserGvgSeason, error) {
	var row umodel.UserGvgSeason
	err := depot.User.Collection(uname.UserGvgSeason).FindOne(ctx, bson.M{"SUID": suid, "season": season}).Decode(&row)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, nil
	}
	return &row, err
}
func SaveGvgSeason(ctx context.Context, row *umodel.UserGvgSeason) error {
	_, err := depot.User.Collection(uname.UserGvgSeason).ReplaceOne(ctx, bson.M{"SUID": row.SUID, "season": row.Season}, row, options.Replace().SetUpsert(true))
	return err
}
func OldestUnsettledGvg(ctx context.Context, suid string, lastSeason int64) (*umodel.UserGvgSeason, error) {
	var row umodel.UserGvgSeason
	err := depot.User.Collection(uname.UserGvgSeason).FindOne(ctx, bson.M{"SUID": suid, "settled": false, "season": bson.M{"$lte": lastSeason}}, options.FindOne().SetSort(bson.D{{Key: "season", Value: 1}})).Decode(&row)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, nil
	}
	return &row, err
}
func GvgRank(ctx context.Context, row *umodel.UserGvgSeason) (int32, int32, error) {
	filter := bson.M{"season": row.Season, "divisionId": row.DivisionID, "guildId": row.GuildID, "ranked": true}
	c := depot.User.Collection(uname.UserGvgSeason)
	total, err := c.CountDocuments(ctx, filter)
	if err != nil {
		return 0, 0, err
	}
	filter["$or"] = bson.A{bson.M{"totalPoint": bson.M{"$gt": row.TotalPoint}}, bson.M{"totalPoint": row.TotalPoint, "SUID": bson.M{"$lt": row.SUID}}}
	above, err := c.CountDocuments(ctx, filter)
	if err != nil {
		return 0, 0, err
	}
	return int32(min(int64(math.MaxInt32), above+1)), int32(min(int64(100), ((above+1)*100+max(1, total)-1)/max(1, total))), nil
}
func GvgLeaders(ctx context.Context, season int64, division, guild string, limit int64) ([]*umodel.UserGvgSeason, error) {
	f := bson.M{"season": season, "divisionId": division, "guildId": guild, "ranked": true}
	// Hydrate only a bounded page; current names/emblems/public IDs can
	// change independently of the recorded scoring deck.
	pipe := mongo.Pipeline{
		{{Key: "$match", Value: f}}, {{Key: "$sort", Value: bson.D{{Key: "totalPoint", Value: -1}, {Key: "SUID", Value: 1}}}}, {{Key: "$limit", Value: limit}},
		{{Key: "$lookup", Value: bson.M{"from": uname.User, "localField": "SUID", "foreignField": "SUID", "as": "player"}}}, {{Key: "$unwind", Value: "$player"}},
		{{Key: "$lookup", Value: bson.M{"from": uname.UserPublic, "localField": "SUID", "foreignField": "serverUserId", "as": "public"}}}, {{Key: "$unwind", Value: "$public"}},
		{{Key: "$set", Value: bson.M{"ranking.name": "$player.name", "ranking.managerLevel": "$player.managerLevel", "ranking.emblemId": "$player.emblemId", "ranking.userId": "$public.publicUserId"}}},
		{{Key: "$project", Value: bson.M{"SUID": 1, "ranking": 1, "totalPoint": 1}}},
	}
	c, err := depot.User.Collection(uname.UserGvgSeason).Aggregate(ctx, pipe)
	if err != nil {
		return nil, err
	}
	var rows []*umodel.UserGvgSeason
	err = c.All(ctx, &rows)
	return rows, err
}
func GuildMemberCount(ctx context.Context, division, guild string) (int64, error) {
	return depot.User.Collection(uname.User).CountDocuments(ctx, bson.M{"divisionId": division, "guildId": guild})
}

type GvgCandidate struct {
	SUID  string `bson:"SUID"`
	Name  string `bson:"name"`
	Level int32  `bson:"managerLevel"`
}

func NearestGuildMembers(ctx context.Context, division, guild string, level int32, pivot string) ([]GvgCandidate, error) {
	var all []GvgCandidate
	for _, direction := range []int{1, -1} {
		levelOp, idOp := "$gt", "$gte"
		if direction < 0 {
			levelOp, idOp = "$lt", "$lt"
		}
		f := bson.M{"divisionId": division, "guildId": guild, "$or": bson.A{
			bson.M{"managerLevel": bson.M{levelOp: level}},
			bson.M{"managerLevel": level, "SUID": bson.M{idOp: pivot}},
		}}
		opts := options.Find().SetProjection(bson.M{"SUID": 1, "managerLevel": 1, "name": 1}).SetSort(bson.D{{Key: "managerLevel", Value: direction}, {Key: "SUID", Value: direction}}).SetLimit(6)
		c, err := depot.User.Collection(uname.User).Find(ctx, f, opts)
		if err != nil {
			return nil, err
		}
		var rows []GvgCandidate
		if err = c.All(ctx, &rows); err != nil {
			return nil, err
		}
		all = append(all, rows...)
	}
	distance := func(n int32) int64 { v := int64(n) - int64(level); return max(v, -v) }
	slices.SortFunc(all, func(a, b GvgCandidate) int {
		return cmp.Or(cmp.Compare(distance(a.Level), distance(b.Level)), cmp.Compare(a.SUID, b.SUID))
	})
	return all, nil
}

func FindBattleCards(ctx context.Context, suid string, ids []string) ([]*ptransaction.UserCard, error) {
	return ucommon.FindAll[ptransaction.UserCard](ctx, uname.UserCard, bson.M{"SUID": suid, "cardId": bson.M{"$in": ids}})
}
func FindBattleCharacters(ctx context.Context, suid string, ids []string) ([]*ptransaction.UserCharacter, error) {
	return ucommon.FindAll[ptransaction.UserCharacter](ctx, uname.UserCharacter, bson.M{"SUID": suid, "characterId": bson.M{"$in": ids}})
}

// ResetDivisionGvg takes the mover off the previous group's current ranking.
// Match rewards already claimed that day remain consumed. Published guild
// points summarize completed battles and survive membership changes.
func ResetDivisionGvg(ctx context.Context, suid, oldDivision, newDivision string, season int64) error {
	_, err := depot.User.Collection(uname.UserGvgSeason).UpdateOne(ctx, bson.M{"SUID": suid, "divisionId": oldDivision, "season": season}, bson.M{"$set": bson.M{"divisionId": newDivision, "points": [7]int64{}, "totalPoint": int64(0), "deckNumber": int32(0), "ranking": nil, "ranked": false, "settled": true}})
	return err
}

func ActiveGuildMemberCount(ctx context.Context, division, guild string, since int64) (int64, error) {
	return depot.User.Collection(uname.User).CountDocuments(ctx, bson.M{"divisionId": division, "guildId": guild, "lastLoginTime": bson.M{"$gte": since}})
}
