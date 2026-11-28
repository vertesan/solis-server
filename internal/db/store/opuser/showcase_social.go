package opuser

import (
	"context"
	"errors"
	"github.com/vertesan/solis-server/internal/db/internal/depot"
	"github.com/vertesan/solis-server/internal/db/model/user/uname"
	"github.com/vertesan/solis-server/internal/db/store/opuser/internal/ucommon"
	"github.com/vertesan/solis-server/internal/proto/penum"
	"github.com/vertesan/solis-server/internal/proto/ptransaction"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"strings"
	"time"
)

type ShowcaseView struct {
	ID   bson.ObjectID              `bson:"_id"`
	SUID string                     `bson:"SUID"`
	Data *ptransaction.UserShowcase `bson:",inline"`
}

func SearchOpenShowcases(ctx context.Context, viewer, tag string, include, exclude []string, after bson.ObjectID, limit int64) ([]*ShowcaseView, error) {
	f := bson.M{"isOpen": true, "thumbnailAssetId": bson.M{"$gt": ""}, "SUID": bson.M{"$nin": append([]string{viewer}, exclude...)}}
	if include != nil {
		if len(include) == 0 {
			return nil, nil
		}
		f["SUID"] = bson.M{"$in": include, "$ne": viewer}
	}
	if tag != "" {
		f["hashTagIds"] = tag
	}
	if !after.IsZero() {
		f["_id"] = bson.M{"$gt": after}
	}
	return ucommon.FindAll[ShowcaseView](ctx, uname.UserShowcase, f, options.Find().SetSort(bson.D{{Key: "_id", Value: 1}}).SetLimit(limit))
}

type showcaseCursor struct {
	Tag   string
	After bson.ObjectID
}

func ShowcaseSearchCursor(ctx context.Context, suid, tag string) (bson.ObjectID, error) {
	c, err := ucommon.FindOne[showcaseCursor](ctx, uname.ShowcaseCursor, bson.M{"_id": suid, "tag": tag})
	if errors.Is(err, mongo.ErrNoDocuments) {
		return bson.NilObjectID, nil
	}
	if err != nil {
		return bson.NilObjectID, err
	}
	return c.After, nil
}
func SaveShowcaseCursor(ctx context.Context, suid, tag string, after bson.ObjectID) error {
	_, err := depot.User.Collection(uname.ShowcaseCursor).UpdateOne(ctx, bson.M{"_id": suid}, bson.M{"$set": bson.M{"tag": tag, "after": after}}, options.UpdateOne().SetUpsert(true))
	return err
}

type ShowcaseVote struct {
	From    string
	To      string
	Number  int32
	Month   int
	Expires time.Time
}

func ShowcaseVotes(ctx context.Context, viewer string, owners []string, month int) ([]*ShowcaseVote, error) {
	if len(owners) == 0 {
		return nil, nil
	}
	return ucommon.FindAll[ShowcaseVote](ctx, uname.ShowcaseVote, bson.M{"from": viewer, "to": bson.M{"$in": owners}, "month": month})
}
func RecordShowcaseVote(ctx context.Context, v *ShowcaseVote) (bool, error) {
	// The composite _id allows at most one vote per visitor, case and JST month.
	id := bson.D{{Key: "from", Value: v.From}, {Key: "to", Value: v.To}, {Key: "number", Value: v.Number}, {Key: "month", Value: v.Month}}
	r, err := depot.User.Collection(uname.ShowcaseVote).UpdateOne(ctx, bson.M{"_id": id}, bson.M{"$setOnInsert": v}, options.UpdateOne().SetUpsert(true))
	if err != nil {
		return false, err
	}
	return r.UpsertedCount != 0, nil
}

type showcaseWallet struct {
	State *ptransaction.UserShowcaseLike `bson:",inline"`
	Day   int64                          `bson:"recoveryDay"`
}

func RecoverShowcaseHearts(ctx context.Context, suid string, day, maximum, recovery int64) (*ptransaction.UserShowcaseLike, error) {
	w, err := ucommon.FindOne[showcaseWallet](ctx, uname.UserShowcaseLike, bson.M{"SUID": suid})
	if errors.Is(err, mongo.ErrNoDocuments) {
		w = &showcaseWallet{State: &ptransaction.UserShowcaseLike{}}
	} else if err != nil {
		return nil, err
	}
	if w.Day >= day {
		return w.State, nil
	}
	if w.Day == 0 {
		w.State.RewardLikeCount = maximum
	} else {
		w.State.RewardLikeCount = min(maximum, w.State.RewardLikeCount+min(day-w.Day, maximum)*recovery)
	}
	w.State.DailyLikeCount = 0
	w.Day = day
	_, err = depot.User.Collection(uname.UserShowcaseLike).UpdateOne(ctx, bson.M{"SUID": suid}, bson.M{"$set": w}, options.UpdateOne().SetUpsert(true))
	return w.State, err
}

type DailySocialRewards struct {
	LoggedIn bool
	Likes    int64
	Rentals  int64
}

func AddSocialReward(ctx context.Context, suid string, day int64, delta DailySocialRewards) error {
	_, err := depot.User.Collection(uname.SocialDaily).UpdateOne(ctx, bson.M{"SUID": suid, "day": day}, bson.M{"$inc": bson.M{"likes": delta.Likes, "rentals": delta.Rentals}}, options.UpdateOne().SetUpsert(true))
	return err
}
func CollectSocialRewards(ctx context.Context, suid string, day int64) (DailySocialRewards, error) {
	filter := bson.M{"SUID": suid, "day": bson.M{"$lt": day}}
	// A long-absent account can have many daily records. Sum them on
	// MongoDB so a login reads at most one result into the server process.
	col := depot.User.Collection(uname.SocialDaily)
	cur, err := col.Aggregate(ctx, mongo.Pipeline{
		{{Key: "$match", Value: filter}},
		{{Key: "$group", Value: bson.M{"_id": nil, "likes": bson.M{"$sum": "$likes"}, "rentals": bson.M{"$sum": bson.M{"$cond": bson.A{"$loggedin", "$rentals", 0}}}}}},
	})
	var total DailySocialRewards
	if err != nil {
		return total, err
	}
	defer cur.Close(ctx)
	if !cur.Next(ctx) {
		return total, cur.Err()
	}
	if err = cur.Decode(&total); err != nil {
		return total, err
	}
	_, err = col.DeleteMany(ctx, filter)
	return total, err
}

func RecordBuddyLender(ctx context.Context, owner, borrower string, day int64, loggedIn bool) error {
	// At most five distinct borrowers can earn medals for the lender per day.
	filter := bson.M{"SUID": owner, "day": day}
	upsert := bson.M{"$setOnInsert": bson.M{"borrowers": bson.A{}}}
	if loggedIn {
		upsert["$set"] = bson.M{"loggedin": true}
	}
	_, err := depot.User.Collection(uname.SocialDaily).UpdateOne(ctx, filter, upsert, options.UpdateOne().SetUpsert(true))
	if err != nil {
		return err
	}
	filter["borrowers"] = bson.M{"$ne": borrower}
	filter["borrowers.4"] = bson.M{"$exists": false}
	_, err = depot.User.Collection(uname.SocialDaily).UpdateOne(ctx, filter, bson.M{"$addToSet": bson.M{"borrowers": borrower}, "$inc": bson.M{"rentals": 1}})
	return err
}

func CurrentBuddyRental(ctx context.Context, suid string, day int64) (*ptransaction.UserBuddy, error) {
	type record struct {
		State *ptransaction.UserBuddy `bson:",inline"`
		Day   int64                   `bson:"rentalDay"`
	}
	row, err := ucommon.FindOne[record](ctx, uname.UserBuddy, bson.M{"SUID": suid})
	if errors.Is(err, mongo.ErrNoDocuments) {
		row = &record{State: &ptransaction.UserBuddy{}}
	} else if err != nil {
		return nil, err
	}
	if row.Day >= day {
		return row.State, nil
	}
	row.Day = day
	row.State.DailyRentalAmount = 0
	_, err = depot.User.Collection(uname.UserBuddy).UpdateOne(ctx, bson.M{"SUID": suid}, bson.M{"$set": row}, options.UpdateOne().SetUpsert(true))
	return row.State, err
}

func MarkSocialLogin(ctx context.Context, suid string, day int64) error {
	_, err := depot.User.Collection(uname.SocialDaily).UpdateOne(ctx, bson.M{"SUID": suid, "day": day}, bson.M{"$set": bson.M{"loggedin": true}})
	return err
}

// IsSocialPhotoShared covers only the selected photo background and saved
// open-case thumbnails. Knowing another player's name or asset ID is insufficient.
func IsSocialPhotoShared(ctx context.Context, suid, publicID, assetID string) (bool, error) {
	pub, err := FindUserPublic(ctx, suid)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if pub.PublicUserId != publicID || assetID == "" {
		return false, nil
	}
	base := strings.TrimSuffix(assetID, "_t")
	err = depot.User.Collection(uname.UserShowcase).FindOne(ctx, bson.M{"SUID": suid, "isOpen": true, "thumbnailAssetId": bson.M{"$in": bson.A{assetID, base}}}, options.FindOne().SetProjection(bson.M{"_id": 1})).Err()
	if err == nil {
		return true, nil
	}
	if !errors.Is(err, mongo.ErrNoDocuments) {
		return false, err
	}
	profile, err := FindUserProfile(ctx, suid)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if profile.BackgroundType != penum.ProfileBackgroundType_ProfileBackgroundType_Photo || profile.FavoritePhotoId == "" {
		return false, nil
	}
	photo, err := FindUserPhoto(ctx, suid, profile.FavoritePhotoId)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return photo.ImageType == penum.PhotoImageType_PhotoImageType_User && (photo.AssetId == assetID || photo.AssetId == base), nil
}

// A term-stable UUID window rotates recommendations without sorting every case.
func RecommendedShowcases(ctx context.Context, viewer, anchor string, include, exclude []string, limit int64) ([]*ShowcaseView, error) {
	var rows []*ShowcaseView
	for _, boundary := range []string{"$gte", "$lt"} {
		owners := bson.M{boundary: anchor, "$nin": append([]string{viewer}, exclude...)}
		if include != nil {
			if len(include) == 0 {
				return nil, nil
			}
			owners["$in"] = include
		}
		f := bson.M{"SUID": owners, "isOpen": true, "thumbnailAssetId": bson.M{"$gt": ""}}
		next, err := ucommon.FindAll[ShowcaseView](ctx, uname.UserShowcase, f, options.Find().SetSort(bson.D{{Key: "SUID", Value: 1}, {Key: "number", Value: 1}}).SetLimit(limit-int64(len(rows))))
		if err != nil {
			return nil, err
		}
		rows = append(rows, next...)
		if int64(len(rows)) >= limit {
			break
		}
	}
	return rows, nil
}
