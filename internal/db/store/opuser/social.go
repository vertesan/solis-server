package opuser

import (
	"context"
	"errors"
	"fmt"
	"github.com/google/uuid"
	"slices"

	"github.com/vertesan/solis-server/internal/db/internal/depot"
	"github.com/vertesan/solis-server/internal/db/model/user/umodel"
	"github.com/vertesan/solis-server/internal/db/model/user/uname"
	"github.com/vertesan/solis-server/internal/db/store/opuser/internal/ucommon"
	"github.com/vertesan/solis-server/internal/proto/ptransaction"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"google.golang.org/protobuf/proto"
)

// Social records reference immutable account UUIDs. They are not portable
// inventory and are removed from both sides whenever an account is removed.
func DeleteSocialReferences(ctx context.Context, suid string) error {
	if err := deleteInviteReferences(ctx, suid); err != nil {
		return err
	}
	for name, filter := range map[string]bson.M{
		uname.SocialFriend:   {"$or": bson.A{bson.M{"from": suid}, bson.M{"to": suid}}},
		uname.ShowcaseVote:   {"$or": bson.A{bson.M{"from": suid}, bson.M{"to": suid}}},
		uname.ShowcaseCursor: {"_id": suid},
		uname.SocialDaily:    {"SUID": suid},
	} {
		if _, err := depot.User.Collection(name).DeleteMany(ctx, filter); err != nil {
			return err
		}
	}
	return nil
}

func ascendingSocialKeys(fields ...string) bson.D {
	keys := make(bson.D, 0, len(fields))
	for _, field := range fields {
		keys = append(keys, bson.E{Key: field, Value: 1})
	}
	return keys
}
func EnsureSocialIndexes(ctx context.Context) error {
	// The driver adds a generated name to unnamed option builders. Each
	// index must receive a fresh builder so names cannot leak between keys.
	unique := func() *options.IndexOptionsBuilder { return options.Index().SetUnique(true) }
	published := func() *options.IndexOptionsBuilder {
		return options.Index().SetPartialFilterExpression(bson.M{"thumbnailAssetId": bson.M{"$gt": ""}})
	}
	for name, indexes := range map[string][]mongo.IndexModel{
		uname.InviteLink: {{Keys: bson.D{{Key: "host", Value: 1}, {Key: "invitedAt", Value: -1}}}},
		uname.SocialFriend: {
			{Keys: ascendingSocialKeys("from", "accepted")},
			{Keys: ascendingSocialKeys("to", "accepted")},
		},
		uname.ShowcaseVote: {
			{Keys: ascendingSocialKeys("from", "month", "to")},
			{Keys: ascendingSocialKeys("to")},
			{Keys: ascendingSocialKeys("expires"), Options: options.Index().SetExpireAfterSeconds(0)},
		},
		uname.UserPublic: {
			{Keys: ascendingSocialKeys("publicUserId"), Options: unique()},
			{Keys: ascendingSocialKeys("serverUserId"), Options: unique()},
		},
		uname.UserPhoto:        {{Keys: ascendingSocialKeys("imageType", "assetId", "SUID")}},
		uname.UserBuddy:        {{Keys: ascendingSocialKeys("SUID"), Options: unique()}},
		uname.UserShowcaseLike: {{Keys: ascendingSocialKeys("SUID"), Options: unique()}},
		uname.UserShowcase: {
			{Keys: ascendingSocialKeys("thumbnailAssetId", "isOpen", "SUID")},
			{Keys: ascendingSocialKeys("isOpen", "SUID", "number"), Options: published()},
			{Keys: ascendingSocialKeys("isOpen", "hashTagIds", "_id"), Options: published()},
		},
		uname.SocialDaily: {{Keys: ascendingSocialKeys("SUID", "day"), Options: unique()}},
		uname.User:        {{Keys: ascendingSocialKeys("SUID", "buddyCardId"), Options: options.Index().SetName("shared_buddy_users").SetPartialFilterExpression(bson.M{"buddyCardId": bson.M{"$gt": ""}})}},
	} {
		if _, err := depot.User.Collection(name).Indexes().CreateMany(ctx, indexes); err != nil {
			return fmt.Errorf("social indexes for %s: %w", name, err)
		}
	}
	return nil
}

func FindSocialPublic(ctx context.Context, id string) (*ptransaction.UserPublic, error) {
	return ucommon.FindOne[ptransaction.UserPublic](ctx, uname.UserPublic, bson.M{"publicUserId": id})
}

// Serialize population limits and cross-account writes against deletions.
func LockSocialAccounts(ctx context.Context, ids ...string) error {
	slices.Sort(ids)
	for _, id := range slices.Compact(ids) {
		res, err := depot.User.Collection(uname.UserPublic).UpdateOne(ctx, bson.M{"serverUserId": id}, bson.M{"$inc": bson.M{"socialRevision": 1}})
		if err != nil {
			return err
		}
		if res.MatchedCount == 0 {
			return mongo.ErrNoDocuments
		}
	}
	return nil
}

type FriendEdge struct {
	Key      string `bson:"_id"`
	From     string `bson:"from"`
	To       string `bson:"to"`
	Accepted bool   `bson:"accepted"`
}

func friendKey(a, b string) string { return min(a, b) + ":" + max(a, b) }
func FindFriendEdge(ctx context.Context, a, b string) (*FriendEdge, error) {
	v, err := ucommon.FindOne[FriendEdge](ctx, uname.SocialFriend, bson.M{"_id": friendKey(a, b)})
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, nil
	}
	return v, err
}
func SaveFriendEdge(ctx context.Context, from, to string, accepted bool) error {
	key := friendKey(from, to)
	_, err := depot.User.Collection(uname.SocialFriend).ReplaceOne(ctx, bson.M{"_id": key}, FriendEdge{key, from, to, accepted}, options.Replace().SetUpsert(true))
	return err
}

type FriendListKind int

const (
	Friends FriendListKind = iota
	IncomingOffers
	OutgoingOffers
)

func friendFilter(suid string, kind FriendListKind) bson.M {
	switch kind {
	case IncomingOffers:
		return bson.M{"to": suid, "accepted": false}
	case OutgoingOffers:
		return bson.M{"from": suid, "accepted": false}
	default:
		return bson.M{"accepted": true, "$or": bson.A{bson.M{"from": suid}, bson.M{"to": suid}}}
	}
}
func FriendCount(ctx context.Context, suid string, kind FriendListKind) (int64, error) {
	return depot.User.Collection(uname.SocialFriend).CountDocuments(ctx, friendFilter(suid, kind))
}
func FriendIDs(ctx context.Context, suid string, kind FriendListKind) ([]string, error) {
	rows, err := ucommon.FindAll[FriendEdge](ctx, uname.SocialFriend, friendFilter(suid, kind))
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(rows))
	for _, r := range rows {
		if r.From == suid {
			ids = append(ids, r.To)
		} else {
			ids = append(ids, r.From)
		}
	}
	slices.Sort(ids)
	return ids, nil
}
func RemoveFriendEdges(ctx context.Context, suid string, kind FriendListKind, other []string) (int64, error) {
	filter := friendFilter(suid, kind)
	if other != nil {
		keys := make([]string, 0, len(other))
		for _, id := range other {
			keys = append(keys, friendKey(id, suid))
		}
		filter["_id"] = bson.M{"$in": keys}
	}
	res, err := depot.User.Collection(uname.SocialFriend).DeleteMany(ctx, filter)
	if err != nil {
		return 0, err
	}
	return res.DeletedCount, nil
}

func RecommendUsers(ctx context.Context, exclude []string, limit int64) ([]string, error) {
	return recommendIDs(ctx, uname.UserPublic, "serverUserId", exclude, false, limit)
}

// Read a bounded window around a random UUID and wrap once at the index
// boundary. This avoids a population-wide random sort and gives older and
// newer managers a chance to appear.
func recommendIDs(ctx context.Context, name, field string, exclude []string, buddy bool, limit int64) ([]string, error) {
	var ids []string
	anchor := uuid.NewString()
	for _, boundary := range []string{"$gte", "$lt"} {
		f := bson.M{field: bson.M{boundary: anchor, "$nin": exclude}}
		opts := options.Find().SetProjection(bson.M{field: 1, "_id": 0}).SetSort(bson.D{{Key: field, Value: 1}}).SetLimit(limit - int64(len(ids)))
		if buddy {
			f["buddyCardId"] = bson.M{"$gt": ""}
			opts.SetHint("shared_buddy_users")
		}
		rows, err := ucommon.FindAll[bson.M](ctx, name, f, opts)
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			if id, ok := (*r)[field].(string); ok {
				ids = append(ids, id)
			}
		}
		if int64(len(ids)) >= limit {
			break
		}
	}
	return ids, nil
}

type SocialProfile struct {
	Public                  *ptransaction.UserPublic
	User                    *ptransaction.User
	Profile                 *ptransaction.UserProfile
	FavoriteCard, BuddyCard *ptransaction.UserCard
	Photo                   *ptransaction.UserPhoto
}

func socialRows[T proto.Message](ctx context.Context, name string, filter bson.M) ([]*umodel.UserStruct[T], error) {
	return ucommon.FindAll[umodel.UserStruct[T]](ctx, name, filter)
}

// Load profile references in bounded indexed batches. Missing accounts are
// excluded; a stale photo or buddy reference does not hide an intact account.
func SocialProfiles(ctx context.Context, ids []string) (map[string]*SocialProfile, error) {
	result := map[string]*SocialProfile{}
	if len(ids) == 0 {
		return result, nil
	}
	filter := bson.M{"SUID": bson.M{"$in": ids}}
	public, err := ucommon.FindAll[ptransaction.UserPublic](ctx, uname.UserPublic, bson.M{"serverUserId": bson.M{"$in": ids}})
	if err != nil {
		return nil, err
	}
	for _, p := range public {
		result[p.ServerUserId] = &SocialProfile{Public: p}
	}
	users, err := socialRows[*ptransaction.User](ctx, uname.User, filter)
	if err != nil {
		return nil, err
	}
	for _, u := range users {
		if r := result[u.SUID]; r != nil {
			r.User = u.Data
		}
	}
	profiles, err := socialRows[*ptransaction.UserProfile](ctx, uname.UserProfile, filter)
	if err != nil {
		return nil, err
	}
	for _, p := range profiles {
		if r := result[p.SUID]; r != nil {
			r.Profile = p.Data
		}
	}
	var cardKeys, photoKeys bson.A
	for id, r := range result {
		if r.User == nil || r.Profile == nil {
			delete(result, id)
			continue
		}
		for _, key := range []string{r.User.BuddyCardId, r.Profile.FavoriteCardId} {
			if key != "" {
				cardKeys = append(cardKeys, bson.M{"SUID": id, "cardId": key})
			}
		}
		if key := r.Profile.FavoritePhotoId; key != "" {
			photoKeys = append(photoKeys, bson.M{"SUID": id, "photoId": key})
		}
	}
	if len(cardKeys) > 0 {
		cards, err := socialRows[*ptransaction.UserCard](ctx, uname.UserCard, bson.M{"$or": cardKeys})
		if err != nil {
			return nil, err
		}
		for _, c := range cards {
			r := result[c.SUID]
			if c.Data.CardId == r.User.BuddyCardId {
				r.BuddyCard = c.Data
			}
			if c.Data.CardId == r.Profile.FavoriteCardId {
				r.FavoriteCard = c.Data
			}
		}
	}
	if len(photoKeys) > 0 {
		photos, err := socialRows[*ptransaction.UserPhoto](ctx, uname.UserPhoto, bson.M{"$or": photoKeys})
		if err != nil {
			return nil, err
		}
		for _, p := range photos {
			result[p.SUID].Photo = p.Data
		}
	}
	return result, nil
}

func RecommendBuddyUsers(ctx context.Context, exclude []string, limit int64) ([]string, error) {
	return recommendIDs(ctx, uname.User, "SUID", exclude, true, limit)
}

func FriendApprovalTime(ctx context.Context, suid string) (int64, error) {
	row, err := ucommon.FindOne[struct {
		Time int64 `bson:"friendApprovedAt"`
	}](ctx, uname.UserPublic, bson.M{"serverUserId": suid}, options.FindOne().SetProjection(bson.M{"friendApprovedAt": 1}))
	if err != nil {
		return 0, err
	}
	return row.Time, nil
}
func RecordFriendApproval(ctx context.Context, from, to string, now int64) error {
	_, err := depot.User.Collection(uname.UserPublic).UpdateMany(ctx, bson.M{"serverUserId": bson.M{"$in": bson.A{from, to}}}, bson.M{"$max": bson.M{"friendApprovedAt": now}})
	return err
}
