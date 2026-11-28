package opuser

import (
	"bytes"
	"cmp"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/mongo"

	"github.com/vertesan/solis-server/internal/db/internal/depot"
	"github.com/vertesan/solis-server/internal/db/model/user/umodel"
	"github.com/vertesan/solis-server/internal/db/model/user/uname"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/proto/penum"
	"github.com/vertesan/solis-server/internal/proto/ptransaction"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"google.golang.org/protobuf/proto"
)

func FindLeagueSeason(ctx context.Context, season, suid string) (*umodel.LeagueSeason, error) {
	return battleFind[umodel.LeagueSeason](ctx, uname.UserLeagueSeason, season+"/"+suid)
}
func SaveLeagueSeason(ctx context.Context, r *umodel.LeagueSeason) error {
	return battleSave(ctx, uname.UserLeagueSeason, r.ID, r)
}
func LeagueRank(ctx context.Context, r *umodel.LeagueSeason) (int32, error) {
	if !r.Joined {
		return 0, nil
	}
	return battleRank(ctx, uname.UserLeagueSeason, &r.BattleMember)
}
func CountLeague(ctx context.Context, r *umodel.LeagueSeason) (int64, error) {
	return depot.User.Collection(uname.UserLeagueSeason).CountDocuments(ctx, bson.M{"season": r.Season, "division": r.Division, "joined": true})
}
func ListLeagueRanking(ctx context.Context, r *umodel.LeagueSeason) ([]*umodel.LeagueSeason, error) {
	return battleList[umodel.LeagueSeason](ctx, uname.UserLeagueSeason, bson.M{"season": r.Season, "division": r.Division, "joined": true}, competitiveOrder, 100)
}
func LeagueDayID(season, suid string, date int64) string {
	return fmt.Sprintf("%s/%s/%d", season, suid, date)
}
func SaveLeagueDay(ctx context.Context, d *umodel.LeagueDay) error {
	return battleSave(ctx, uname.UserLeagueDay, d.ID, d)
}
func FindLeagueDay(ctx context.Context, season, suid string, date int64) (*umodel.LeagueDay, error) {
	return battleFind[umodel.LeagueDay](ctx, uname.UserLeagueDay, LeagueDayID(season, suid, date))
}
func ListLeagueDays(ctx context.Context, season, suid string) ([]*umodel.LeagueDay, error) {
	return battleList[umodel.LeagueDay](ctx, uname.UserLeagueDay, bson.M{"season": season, "SUID": suid}, bson.D{{Key: "date", Value: -1}}, 8)
}
func FindLeagueOpponents(ctx context.Context, d *umodel.LeagueDay) ([]*umodel.LeagueDay, error) {
	filter := bson.M{"season": d.Season, "division": d.Division, "date": d.Date, "ready": true, "$or": bson.A{bson.M{"point": bson.M{"$gt": d.Point}}, bson.M{"point": d.Point, "SUID": bson.M{"$lt": d.SUID}}}}
	higher, err := battleList[umodel.LeagueDay](ctx, uname.UserLeagueDay, filter, bson.D{{Key: "point", Value: 1}, {Key: "SUID", Value: -1}}, 3)
	if err != nil {
		return nil, err
	}
	filter["$or"] = bson.A{bson.M{"point": bson.M{"$lt": d.Point}}, bson.M{"point": d.Point, "SUID": bson.M{"$gt": d.SUID}}}
	lower, err := battleList[umodel.LeagueDay](ctx, uname.UserLeagueDay, filter, competitiveOrder, 3)
	if err != nil {
		return nil, err
	}
	rows := append(higher, lower...)
	diff := func(p int64) int64 {
		if p > d.Point {
			return p - d.Point
		}
		return d.Point - p
	}
	slices.SortFunc(rows, func(a, b *umodel.LeagueDay) int {
		return cmp.Or(cmp.Compare(diff(a.Point), diff(b.Point)), cmp.Compare(a.SUID, b.SUID))
	})
	return rows[:min(len(rows), 3)], nil
}
func ReplaceLeagueDeck(ctx context.Context, suid, season string, typ penum.LeagueDeckType, positions []*ptransaction.UserDeckPosition) error {
	_, err := depot.User.Collection(uname.UserLeagueDeckPosition).DeleteMany(ctx, bson.M{"SUID": suid, "leagueSeasonId": season, "deckType": typ})
	if err != nil {
		return err
	}
	for _, p := range positions {
		if err := UpsertUserLeagueDeckPosition(ctx, suid, &ptransaction.UserLeagueDeckPosition{
			LeagueSeasonId:   season,
			DeckType:         typ,
			Position:         p.Position,
			CardId:           p.CardId,
			Part1AccessoryId: p.Part1AccessoryId,
			Part2AccessoryId: p.Part2AccessoryId,
			PhotoIds:         p.PhotoIds,
			CostumeId:        p.CostumeId,
			HairId:           p.HairId,
		}); err != nil {
			return err
		}
	}
	return nil
}
func LeaguePositions(ctx context.Context, suid, season string) ([2][]*ptransaction.UserDeckPosition, error) {
	var decks [2][]*ptransaction.UserDeckPosition
	rows, err := battleList[ptransaction.UserLeagueDeckPosition](ctx, uname.UserLeagueDeckPosition, bson.M{"SUID": suid, "leagueSeasonId": season}, bson.D{{Key: "position", Value: 1}}, 10)
	if err != nil {
		return decks, err
	}
	for _, p := range rows {
		if p.DeckType < 1 || p.DeckType > 2 {
			continue
		}
		idx := int(p.DeckType) - 1
		decks[idx] = append(decks[idx], &ptransaction.UserDeckPosition{
			Position:         p.Position,
			CardId:           p.CardId,
			Part1AccessoryId: p.Part1AccessoryId,
			Part2AccessoryId: p.Part2AccessoryId,
			PhotoIds:         p.PhotoIds,
			CostumeId:        p.CostumeId,
			HairId:           p.HairId,
		})
	}
	return decks, nil
}
func PruneLeaguePositions(ctx context.Context, suid string, active, next string) error {
	_, err := depot.User.Collection(uname.UserLeagueDeckPosition).DeleteMany(ctx, bson.M{"SUID": suid, "leagueSeasonId": bson.M{"$nin": bson.A{active, next}}})
	return err
}
func FindLeagueCard(ctx context.Context, season, suid, id string) (*umodel.LeagueCardStat, error) {
	return battleFind[umodel.LeagueCardStat](ctx, uname.UserLeagueCardStat, season+"/"+suid+"/"+id)
}
func SaveLeagueCard(ctx context.Context, r *umodel.LeagueCardStat) error {
	return battleSave(ctx, uname.UserLeagueCardStat, r.ID, r)
}
func ListOwnLeagueCards(ctx context.Context, season, suid string) ([]*umodel.LeagueCardStat, error) {
	return battleList[umodel.LeagueCardStat](ctx, uname.UserLeagueCardStat, bson.M{"SUID": suid, "season": season}, bson.D{{Key: "cardId", Value: 1}}, 210)
}
func ListLeagueCardRanks(ctx context.Context, season, division, metric string) ([]*umodel.LeagueCardStat, error) {
	if metric != "rate" && metric != "highest" && metric != "mvp" {
		return nil, fmt.Errorf("invalid league card metric")
	}
	return battleList[umodel.LeagueCardStat](ctx, uname.UserLeagueCardStat, bson.M{"season": season, "division": division, metric: bson.M{"$gt": 0}}, bson.D{{Key: metric, Value: -1}, {Key: "SUID", Value: 1}, {Key: "cardId", Value: 1}}, 100)
}

type leagueReplay struct {
	Season       string    `bson:"season"`
	ID           string    `bson:"_id"`
	SUID         string    `bson:"SUID"`
	OpponentSUID string    `bson:"opponentSUID"`
	ExpiresAt    time.Time `bson:"expiresAt"`
	Payload      []byte
}

func leagueReplayID(dayID, opponent string, deckType penum.LeagueDeckType) string {
	return fmt.Sprintf("%s/%s/%d", dayID, opponent, deckType)
}
func SaveLeagueReplay(ctx context.Context, d *umodel.LeagueDay, other string, typ penum.LeagueDeckType, result *papi.LiveResult) error {
	if proto.Size(result) > QuestLiveReplayMaxBytes {
		return fmt.Errorf("league replay exceeds size limit")
	}
	raw, err := proto.Marshal(result)
	if err != nil {
		return err
	}
	var buf bytes.Buffer
	w, err := gzip.NewWriterLevel(&buf, gzip.BestSpeed)
	if err != nil {
		return err
	}
	if _, err := w.Write(raw); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	if buf.Len() > 15<<20 {
		return fmt.Errorf("league replay exceeds storage limit")
	}
	r := leagueReplay{Season: d.Season, ID: leagueReplayID(d.ID, other, typ), SUID: d.SUID, OpponentSUID: other, ExpiresAt: d.ExpiresAt, Payload: buf.Bytes()}
	return battleSave(ctx, uname.UserLeagueReplay, r.ID, &r)
}
func GetLeagueReplay(ctx context.Context, dayID, other string, typ penum.LeagueDeckType) (*papi.LiveResult, error) {
	r, err := battleFind[leagueReplay](ctx, uname.UserLeagueReplay, leagueReplayID(dayID, other, typ))
	if err != nil {
		return nil, err
	}
	z, err := gzip.NewReader(bytes.NewReader(r.Payload))
	if err != nil {
		return nil, err
	}
	defer z.Close()
	data, err := io.ReadAll(io.LimitReader(z, QuestLiveReplayMaxBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > QuestLiveReplayMaxBytes {
		return nil, fmt.Errorf("league replay exceeds decode limit")
	}
	result := &papi.LiveResult{}
	return result, proto.Unmarshal(data, result)
}

func PendingLeagueDays(ctx context.Context, before int64) ([]*umodel.LeagueDay, error) {
	return battleList[umodel.LeagueDay](ctx, uname.UserLeagueDay, bson.M{"ready": true, "settled": false, "date": bson.M{"$lte": before}, "$or": bson.A{bson.M{"retryAfter": nil}, bson.M{"retryAfter": bson.M{"$lte": time.Now().UnixMilli()}}}}, bson.D{{Key: "date", Value: 1}, {Key: "_id", Value: 1}}, 16)
}

func DeferLeagueDay(ctx context.Context, id string, until int64) error {
	_, err := depot.User.Collection(uname.UserLeagueDay).UpdateOne(ctx, bson.M{"_id": id, "settled": false}, bson.M{"$set": bson.M{"retryAfter": until}})
	return err
}

func UnclaimedLeagueSeason(ctx context.Context, suid string, now int64) (*umodel.LeagueSeason, error) {
	var row umodel.LeagueSeason
	err := depot.User.Collection(uname.UserLeagueSeason).FindOne(ctx, bson.M{"SUID": suid, "endsAt": bson.M{"$lte": now}, "rewardReceived": bson.M{"$ne": true}, "$or": bson.A{bson.M{"wins": bson.M{"$gt": 0}}, bson.M{"losses": bson.M{"$gt": 0}}}}, options.FindOne().SetSort(bson.D{{Key: "endsAt", Value: 1}})).Decode(&row)
	return &row, err
}

func ClaimLeagueDay(ctx context.Context, id string, now int64) (bool, error) {
	result, err := depot.User.Collection(uname.UserLeagueDay).UpdateOne(ctx, bson.M{"_id": id, "ready": true, "settled": false, "$or": bson.A{bson.M{"retryAfter": nil}, bson.M{"retryAfter": bson.M{"$lte": now}}}}, bson.M{"$set": bson.M{"retryAfter": now + 3*time.Minute.Milliseconds()}})
	if err != nil {
		return false, err
	}
	return result.MatchedCount == 1, nil
}

// First reads can race a save or settlement. Only initialize on insert, then
// return the current row rather than replacing points with a stale zero value.
func EnrollLeague(ctx context.Context, r *umodel.LeagueSeason) (*umodel.LeagueSeason, error) {
	var stored umodel.LeagueSeason
	err := depot.User.Collection(uname.UserLeagueSeason).FindOneAndUpdate(ctx, bson.M{"_id": r.ID}, bson.M{"$setOnInsert": r}, options.FindOneAndUpdate().SetUpsert(true).SetReturnDocument(options.After)).Decode(&stored)
	return &stored, err
}

// Only ready days of this particular division/grade can affect its final
// standings. A deferred job in another group must never prevent settlement.
func LeagueCohortPending(ctx context.Context, r *umodel.LeagueSeason) (bool, error) {
	err := depot.User.Collection(uname.UserLeagueDay).FindOne(ctx, bson.M{"season": r.Season, "division": r.Division, "ready": true, "settled": false, "date": bson.M{"$lte": r.EndsAt}}, options.FindOne().SetProjection(bson.M{"_id": 1})).Err()
	if errors.Is(err, mongo.ErrNoDocuments) {
		return false, nil
	}
	return err == nil, err
}

// Freeze the outcome once. A late result read cannot overwrite an earlier
// payout, nor can later account deletion cause the recipient's grade to
// disagree with the rank that was used for their payout.
func FreezeLeagueResult(ctx context.Context, r *umodel.LeagueSeason, result *papi.LeagueSeasonResultInfo) error {
	write, err := depot.User.Collection(uname.UserLeagueSeason).UpdateOne(ctx, bson.M{"_id": r.ID, "finalResult": nil}, bson.M{"$set": bson.M{"finalResult": result}})
	if err != nil {
		return err
	}
	if write.MatchedCount != 0 {
		r.FinalResult = result
		return nil
	}
	stored, err := FindLeagueSeason(ctx, r.Season, r.SUID)
	if err != nil {
		return err
	}
	if stored.FinalResult == nil {
		return fmt.Errorf("league final result missing after freeze")
	}
	r.FinalResult = stored.FinalResult
	return nil
}
