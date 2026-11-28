package opuser

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/vertesan/solis-server/internal/db/internal/depot"
	"github.com/vertesan/solis-server/internal/db/model/user/umodel"
	"github.com/vertesan/solis-server/internal/db/model/user/uname"
	"github.com/vertesan/solis-server/internal/db/store/opmaster"
	"github.com/vertesan/solis-server/internal/db/store/opuser/internal/ucommon"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/proto/penum"
	"github.com/vertesan/solis-server/internal/proto/ptransaction"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// Scores stay on their authoritative progress documents. Sorting and counting use
// the same compound index, including the deterministic tie breaker.
type Leaderboard struct{ Collection, KeyField, ScoreField string }

var (
	CompanyBoard       = Leaderboard{uname.UserCompany, "", "rankScore"}
	CharacterBoard     = Leaderboard{uname.UserCharacter, "characterId", "rankScore"}
	HierarchyBoard     = Leaderboard{uname.UserHierarchy, "", "rankScore"}
	FanEventBoard      = Leaderboard{uname.UserFanEventRanking, "activityFanEventId", "bestScore"}
	ContestBoard       = Leaderboard{uname.UserQuest, "questId", "highestScore"}
	SeasonContestBoard = Leaderboard{uname.UserQuest, "questId", "currentRankingHighestScore"}
	TowerBoard         = Leaderboard{uname.UserArea, "areaId", "rankFloor"}
	LatestClearBoard   = Leaderboard{uname.UserQuestLiveHistory, "questId", "latestClearTime"}
)

type RankingRow struct {
	SUID         string   `bson:"SUID"`
	PublicID     string   `bson:"publicId"`
	Name         string   `bson:"name"`
	EmblemID     string   `bson:"emblemId"`
	ManagerLevel int32    `bson:"managerLevel"`
	Score        int64    `bson:"score"`
	CharacterIDs []string `bson:"characterIds"`
	Enjoy        int64    `bson:"enjoyPoint"`
	Salary       int64    `bson:"salaryPoint"`
	Trust        int64    `bson:"trustPoint"`
}

func (b Leaderboard) filter(division, key string) bson.M {
	f := bson.M{"rankDivision": division}
	if b == HierarchyBoard {
		f["rankAfter"] = bson.M{"$not": bson.M{"$gt": time.Now().UnixMilli()}}
	}
	if b.KeyField != "" {
		f[b.KeyField] = key
	}
	return f
}

func (b Leaderboard) Position(ctx context.Context, division, key, suid string, score int64, extra bson.M) (int32, error) {
	f := b.filter(division, key)
	for k, v := range extra {
		f[k] = v
	}
	f["$or"] = bson.A{bson.M{b.ScoreField: bson.M{"$gt": score}}, bson.M{b.ScoreField: score, "SUID": bson.M{"$lt": suid}}}
	n, e := depot.User.Collection(b.Collection).CountDocuments(ctx, f)
	return int32(min(n+1, math.MaxInt32)), e
}

func (b Leaderboard) Leaders(ctx context.Context, division, key string, minScore int64, limit int, extra bson.M) ([]RankingRow, error) {
	// Bound one protobuf page even when a private master sets a larger display count.
	limit = min(limit, 1000)
	if limit <= 0 {
		return nil, nil
	}
	f := b.filter(division, key)
	f[b.ScoreField] = bson.M{"$gte": minScore}
	for k, v := range extra {
		f[k] = v
	}
	// Sort by the score index, then discard missing identities before limiting
	// the page. A deleted legacy identity cannot displace the next live entry.
	pipeline := mongo.Pipeline{
		{{Key: "$match", Value: f}},
		{{Key: "$sort", Value: bson.D{{Key: b.ScoreField, Value: -1}, {Key: "SUID", Value: 1}}}},
		{{Key: "$lookup", Value: bson.M{"from": uname.User, "localField": "SUID", "foreignField": "SUID", "as": "player"}}},
		{{Key: "$unwind", Value: "$player"}},
		{{Key: "$match", Value: bson.M{"player.divisionId": division}}},
		{{Key: "$lookup", Value: bson.M{"from": uname.UserPublic, "localField": "SUID", "foreignField": "serverUserId", "as": "public"}}},
		{{Key: "$unwind", Value: "$public"}},
		{{Key: "$limit", Value: int64(limit)}},
		{{Key: "$project", Value: bson.M{
			"_id": 0, "SUID": 1, "publicId": "$public.publicUserId",
			"name": "$player.name", "managerLevel": "$player.managerLevel", "emblemId": "$player.emblemId",
			"score": "$" + b.ScoreField, "characterIds": 1, "enjoyPoint": 1, "trustPoint": 1, "salaryPoint": 1,
		}}},
	}
	cursor, err := depot.User.Collection(b.Collection).Aggregate(ctx, pipeline)
	if err != nil {
		return nil, err
	}
	var rows []RankingRow
	err = cursor.All(ctx, &rows)
	return rows, err
}

func EnsureLeaderboardIndexes(ctx context.Context) error {
	for _, b := range []Leaderboard{CompanyBoard, CharacterBoard, HierarchyBoard, FanEventBoard, ContestBoard, SeasonContestBoard, TowerBoard, LatestClearBoard} {
		keys := bson.D{{Key: "rankDivision", Value: 1}}
		if b.KeyField != "" {
			keys = append(keys, bson.E{Key: b.KeyField, Value: 1})
		}
		if b == SeasonContestBoard {
			keys = append(keys, bson.E{Key: "currentRankingSeasonID", Value: 1})
		}
		keys = append(keys, bson.E{Key: b.ScoreField, Value: -1}, bson.E{Key: "SUID", Value: 1})
		if b == HierarchyBoard {
			// Exact position counts also need the move cooldown. Keep it after
			// the sort and tie-break keys so the same index serves top pages.
			keys = append(keys, bson.E{Key: "rankAfter", Value: 1})
		}
		if _, e := depot.User.Collection(b.Collection).Indexes().CreateOne(ctx, mongo.IndexModel{Keys: keys}); e != nil {
			return e
		}
	}
	return nil
}

type rankedDocument[T any] struct {
	SUID     string `bson:"SUID"`
	Data     T      `bson:",inline"`
	Division string `bson:"rankDivision"`
	Score    *int64 `bson:"rankScore,omitempty"`
}

func upsertRanked[T any](ctx context.Context, c string, suid string, filter bson.M, data T, score int64) error {
	owner, err := FindUser(ctx, suid)
	if err != nil {
		return err
	}
	row := rankedDocument[T]{SUID: suid, Data: data, Division: owner.DivisionId}
	switch c {
	case uname.UserCompany, uname.UserCharacter, uname.UserHierarchy:
		row.Score = &score
	}
	return ucommon.UpsertOne(ctx, c, filter, &row)
}

func rankSum(parts ...int64) (int64, error) {
	var sum int64
	for _, v := range parts {
		if v < 0 || sum > math.MaxInt64-v {
			return 0, fmt.Errorf("invalid leaderboard points")
		}
		sum += v
	}
	return sum, nil
}

// RecordTowerFloor follows the master's progression order, including numbered
// subtowers and non-contiguous imported clears.
func RecordTowerFloor(ctx context.Context, suid, area string, floor int32) error {
	user, err := FindUser(ctx, suid)
	if err != nil {
		return err
	}
	_, err = depot.User.Collection(uname.UserArea).UpdateOne(ctx, bson.M{"SUID": suid, "areaId": area}, bson.M{"$max": bson.M{"rankFloor": floor}, "$set": bson.M{"rankDivision": user.DivisionId}}, options.UpdateOne().SetUpsert(true))
	return err
}

type towerStage struct {
	area  string
	floor int32
}

func towerFloors(ctx context.Context) (map[string]towerStage, error) {
	areas, err := opmaster.FindAllAreas(ctx)
	if err != nil {
		return nil, err
	}
	stages := map[string]towerStage{}
	for _, a := range areas {
		if a.Type != penum.AreaType_AreaType_Tower && a.Type != penum.AreaType_AreaType_SubTower {
			continue
		}
		for i, id := range a.QuestIds {
			stages[id] = towerStage{area: a.Id, floor: int32(i + 1)}
		}
	}
	return stages, nil
}

func updateTowerFloors(ctx context.Context, suid string, quests []*ptransaction.UserQuest) error {
	stages, err := towerFloors(ctx)
	if err != nil {
		return err
	}
	return restoreTowerFloors(ctx, suid, quests, stages)
}

func restoreTowerFloors(ctx context.Context, suid string, quests []*ptransaction.UserQuest, stages map[string]towerStage) error {
	highest := map[string]int32{}
	for _, q := range quests {
		if stage, ok := stages[q.QuestId]; ok && q.LastClearedTime > 0 {
			highest[stage.area] = max(highest[stage.area], stage.floor)
		}
	}
	for area, floor := range highest {
		if err := RecordTowerFloor(ctx, suid, area, floor); err != nil {
			return err
		}
	}
	return nil
}

func rankingSumExpr(fields ...string) bson.M {
	a := bson.A{}
	for _, f := range fields {
		a = append(a, bson.M{"$ifNull": bson.A{"$" + f, 0}})
	}
	return bson.M{"$add": a}
}

// RestoreRankFields also runs for old native/official backups, whose source
// progress is authoritative and may predate the indexed fields.
func restoreRankFields(ctx context.Context, suid, division string, movedAt int64, stages map[string]towerStage) error {
	for _, collection := range []string{uname.UserCompany, uname.UserCharacter, uname.UserHierarchy, uname.UserFanEventRanking, uname.UserQuest, uname.UserArea, uname.UserQuestLiveHistory} {
		set := bson.M{"rankDivision": bson.M{"$literal": division}}
		switch collection {
		case uname.UserCharacter:
			set["rankScore"] = rankingSumExpr("companyEnjoyPoint")
		case uname.UserCompany:
			set["rankScore"] = rankingSumExpr("enjoyPoint", "trustPoint", "salaryPoint")
		case uname.UserHierarchy:
			set["rankScore"] = rankingSumExpr("currentFixedPoint", "currentVariablePoint")
			set["rankAfter"] = movedAt + VenusMoveDelay.Milliseconds()
		}
		_, err := depot.User.Collection(collection).UpdateMany(ctx, bson.M{"SUID": suid}, mongo.Pipeline{{{Key: "$set", Value: set}}})
		if err != nil {
			return err
		}
	}
	qs, err := FindAllUserQuests(ctx, suid)
	if err != nil {
		return err
	}
	if err := restoreTowerFloors(ctx, suid, qs, stages); err != nil {
		return err
	}
	histories, err := ucommon.FindAll[struct {
		ID    string `bson:"_id"`
		Clear string `bson:"latestClearId"`
	}](ctx, uname.UserQuestLiveHistory, bson.M{"SUID": suid, "latestClearId": bson.M{"$gt": ""}})
	if err != nil {
		return err
	}
	for _, h := range histories {
		var r struct {
			CreatedAt int64 `bson:"createdAt"`
		}
		err := depot.User.Collection(uname.UserQuestLiveReplay).FindOne(ctx, bson.M{"_id": h.Clear, "SUID": suid}, options.FindOne().SetProjection(bson.M{"createdAt": 1})).Decode(&r)
		if err == mongo.ErrNoDocuments {
			continue
		}
		if err != nil {
			return err
		}
		if _, err = depot.User.Collection(uname.UserQuestLiveHistory).UpdateOne(ctx, bson.M{"_id": h.ID}, bson.M{"$set": bson.M{"latestClearTime": r.CreatedAt}}); err != nil {
			return err
		}
	}
	return nil
}

func BackfillLeaderboards(ctx context.Context) error {
	stages, err := towerFloors(ctx)
	if err != nil {
		return err
	}
	cur, err := depot.User.Collection(uname.User).Aggregate(ctx, mongo.Pipeline{
		{{Key: "$lookup", Value: bson.M{"from": uname.UserPublic, "localField": "SUID", "foreignField": "serverUserId", "as": "identity"}}},
		{{Key: "$match", Value: bson.M{"identity.0": bson.M{"$exists": true}}}},
		{{Key: "$project", Value: bson.M{"SUID": 1, "divisionId": 1, "divisionMovedTime": 1}}},
	}, options.Aggregate().SetBatchSize(64))
	if err != nil {
		return err
	}
	defer cur.Close(ctx)
	for cur.Next(ctx) {
		var u struct {
			SUID     string `bson:"SUID"`
			Division string `bson:"divisionId"`
			Moved    int64  `bson:"divisionMovedTime"`
		}
		if err := cur.Decode(&u); err != nil {
			return err
		}
		if err := restoreRankFields(ctx, u.SUID, u.Division, u.Moved, stages); err != nil {
			return err
		}
	}
	return cur.Err()
}

func RankReplays(ctx context.Context, owners map[string]string, best bool) (map[string]*umodel.UserQuestLiveReplay, error) {
	result := map[string]*umodel.UserQuestLiveReplay{}
	if len(owners) == 0 {
		return result, nil
	}
	terms := bson.A{}
	for suid, id := range owners {
		terms = append(terms, bson.M{"SUID": suid, "questId": id})
	}
	histories, err := ucommon.FindAll[umodel.UserQuestLiveHistory](ctx, uname.UserQuestLiveHistory, bson.M{"$or": terms})
	if err != nil {
		return nil, err
	}
	ids := []string{}
	selected := map[string]string{}
	for _, h := range histories {
		id := h.LatestClearID
		if best {
			id = h.BestID
		}
		if id != "" {
			ids = append(ids, id)
			selected[h.SUID] = id
		}
	}
	replays, err := ucommon.FindAll[umodel.UserQuestLiveReplay](ctx, uname.UserQuestLiveReplay, bson.M{"_id": bson.M{"$in": ids}})
	if err != nil {
		return nil, err
	}
	for _, r := range replays {
		if selected[r.SUID] == r.ID && owners[r.SUID] == r.QuestID {
			result[r.SUID] = r
		}
	}
	return result, nil
}

func TowerFloor(ctx context.Context, suid, area string) (int, error) {
	var r struct {
		Floor int `bson:"rankFloor"`
	}
	err := depot.User.Collection(uname.UserArea).FindOne(ctx, bson.M{"SUID": suid, "areaId": area}).Decode(&r)
	if err == mongo.ErrNoDocuments {
		return 0, nil
	}
	return r.Floor, err
}

func RestoreUserRankings(ctx context.Context, suid string) error {
	u, e := FindUser(ctx, suid)
	if e != nil {
		return e
	}
	stages, err := towerFloors(ctx)
	if err != nil {
		return err
	}
	return restoreRankFields(ctx, suid, u.DivisionId, u.DivisionMovedTime, stages)
}

type RankingDeck struct {
	Name  string
	Cards []*papi.LastCardInfo
}

func RankingDecks(ctx context.Context, ids []string) (map[string]*RankingDeck, error) {
	out := map[string]*RankingDeck{}
	if len(ids) == 0 {
		return out, nil
	}
	decks, err := depot.User.Collection(uname.UserDeck).Aggregate(ctx, mongo.Pipeline{
		{{Key: "$match", Value: bson.M{"SUID": bson.M{"$in": ids}}}}, {{Key: "$sort", Value: bson.D{{Key: "SUID", Value: 1}, {Key: "number", Value: 1}}}}, {{Key: "$group", Value: bson.M{"_id": "$SUID", "number": bson.M{"$first": "$number"}, "name": bson.M{"$first": "$name"}}}},
	})
	if err != nil {
		return nil, err
	}
	var ds []struct {
		ID     string `bson:"_id"`
		Number int32  `bson:"number"`
		Name   string `bson:"name"`
	}
	if err := decks.All(ctx, &ds); err != nil {
		return nil, err
	}
	terms := bson.A{}
	for _, d := range ds {
		out[d.ID] = &RankingDeck{Name: d.Name}
		terms = append(terms, bson.M{"SUID": d.ID, "number": d.Number})
	}
	if len(terms) == 0 {
		return out, nil
	}
	positions, err := ucommon.FindAll[umodel.UserStruct[*ptransaction.UserDeckPosition]](ctx, uname.UserDeckPosition, bson.M{"$or": terms}, options.Find().SetSort(bson.D{{Key: "SUID", Value: 1}, {Key: "position", Value: 1}}))
	if err != nil {
		return nil, err
	}
	terms = bson.A{}
	for _, p := range positions {
		if p.Data != nil && p.Data.CardId != "" {
			terms = append(terms, bson.M{"SUID": p.SUID, "cardId": p.Data.CardId})
		}
	}
	if len(terms) == 0 {
		return out, nil
	}
	cards, err := ucommon.FindAll[umodel.UserStruct[*ptransaction.UserCard]](ctx, uname.UserCard, bson.M{"$or": terms}, options.Find().SetProjection(bson.M{"SUID": 1, "cardId": 1, "level": 1, "rarity": 1, "evolutionLevel": 1}))
	if err != nil {
		return nil, err
	}
	byID := map[[2]string]*ptransaction.UserCard{}
	for _, c := range cards {
		byID[[2]string{c.SUID, c.Data.CardId}] = c.Data
	}
	for _, p := range positions {
		c := byID[[2]string{p.SUID, p.Data.GetCardId()}]
		if c == nil {
			continue
		}
		d := out[p.SUID]
		d.Cards = append(d.Cards, &papi.LastCardInfo{Position: p.Data.Position, CardId: c.CardId, Rarity: c.Rarity, Level: c.Level, EvolutionLevel: c.EvolutionLevel})
	}
	return out, nil
}

// An empty configured division retains its seed average until the first member joins.
func DivisionAverageLevels(ctx context.Context, divisions []*papi.DivisionInfo) error {
	cur, err := depot.User.Collection(uname.User).Aggregate(ctx, mongo.Pipeline{{{Key: "$group", Value: bson.M{"_id": "$divisionId", "average": bson.M{"$avg": "$managerLevel"}}}}})
	if err != nil {
		return err
	}
	var levels []struct {
		ID      string  `bson:"_id"`
		Average float64 `bson:"average"`
	}
	if err := cur.All(ctx, &levels); err != nil {
		return err
	}
	byID := map[string]int32{}
	for _, l := range levels {
		byID[l.ID] = int32(l.Average)
	}
	for _, d := range divisions {
		if avg, ok := byID[d.Id]; ok {
			d.LevelAvg = avg
		}
	}
	slices.SortStableFunc(divisions, func(a, b *papi.DivisionInfo) int {
		return cmp.Or(cmp.Compare(a.LevelAvg, b.LevelAvg), cmp.Compare(a.Id, b.Id))
	})
	return nil
}

const VenusMoveDelay = 14 * 24 * time.Hour

func MoveRankings(ctx context.Context, suid, division string, now int64) error {
	if err := ucommon.Delete(ctx, uname.UserFanEventRanking, bson.M{"SUID": suid}); err != nil {
		return err
	}
	for _, c := range []string{uname.UserCompany, uname.UserHierarchy, uname.UserCharacter, uname.UserQuest, uname.UserArea, uname.UserQuestLiveHistory} {
		set := bson.M{"rankDivision": division}
		if c == uname.UserHierarchy {
			set["rankAfter"] = now + VenusMoveDelay.Milliseconds()
		}
		if _, err := depot.User.Collection(c).UpdateMany(ctx, bson.M{"SUID": suid}, bson.M{"$set": set}); err != nil {
			return err
		}
	}
	areas, err := opmaster.FindAllAreas(ctx)
	if err != nil {
		return err
	}
	var contests []string
	for _, a := range areas {
		if a.Type == penum.AreaType_AreaType_Contest {
			contests = append(contests, a.QuestIds...)
		}
	}
	filter := bson.M{"SUID": suid, "questId": bson.M{"$in": contests}}
	// highestRank records the lifetime reward bracket already paid.
	_, err = depot.User.Collection(uname.UserQuest).UpdateMany(ctx, filter, bson.M{"$set": bson.M{"highestScore": 0, "highestScoreTime": 0, "highestScoreRank": 0, "currentRankingHighestRank": 0, "currentRankingHighestScore": 0, "currentRankingHighestScoreTime": 0, "currentRankingSeasonID": ""}})
	if err != nil {
		return err
	}
	_, err = depot.User.Collection(uname.UserQuestLiveHistory).UpdateMany(ctx, filter, bson.M{"$set": bson.M{"bestId": "", "latestClearId": "", "latestClearTime": 0}})
	return err
}
