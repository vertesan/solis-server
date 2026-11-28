package opuser

import (
	"context"
	"github.com/vertesan/solis-server/internal/db/internal/depot"
	"github.com/vertesan/solis-server/internal/db/model/user/umodel"
	"github.com/vertesan/solis-server/internal/db/model/user/uname"
	"github.com/vertesan/solis-server/internal/proto/penum"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"slices"
)

type SocialPhotoImage struct {
	Name                string
	Original, Thumbnail *umodel.UserPhotoImageMetadata
}

// SharedPhotoImages resolves unqualified asset IDs only through explicitly
// published profile photos or open showcases. A collision between publishers
// cannot identify an owner from this RPC's request and is left unresolved.
func SharedPhotoImages(ctx context.Context, ids []string) (map[string]SocialPhotoImage, error) {
	out := map[string]SocialPhotoImage{}
	for chunk := range slices.Chunk(ids, 128) {
		if err := sharedPhotoChunk(ctx, chunk, out); err != nil {
			return nil, err
		}
	}
	return out, nil
}
func sharedPhotoChunk(ctx context.Context, ids []string, out map[string]SocialPhotoImage) error {
	requested := bson.M{"$in": ids}
	owners := map[string]string{}
	collect := func(collection string, pipeline mongo.Pipeline, key string) error {
		pipeline = append(pipeline, bson.D{{Key: "$group", Value: bson.M{"_id": "$" + key, "first": bson.M{"$min": "$SUID"}, "last": bson.M{"$max": "$SUID"}}}})
		cur, err := depot.User.Collection(collection).Aggregate(ctx, pipeline)
		if err != nil {
			return err
		}
		var rows []struct {
			ID          string `bson:"_id"`
			First, Last string
		}
		if err = cur.All(ctx, &rows); err != nil {
			return err
		}
		for _, row := range rows {
			old, seen := owners[row.ID]
			if row.First == row.Last && (!seen || old == row.First) {
				owners[row.ID] = row.First
			} else {
				owners[row.ID] = ""
			}
		}
		return nil
	}
	if err := collect(uname.UserShowcase, mongo.Pipeline{{{Key: "$match", Value: bson.M{"isOpen": true, "thumbnailAssetId": requested}}}}, "thumbnailAssetId"); err != nil {
		return err
	}
	// User-generated images have individual asset IDs; shared master artwork
	// is not a player upload. Match the selected photo in the same profile.
	pipe := mongo.Pipeline{
		{{Key: "$match", Value: bson.M{"imageType": penum.PhotoImageType_PhotoImageType_User, "assetId": requested}}},
		{{Key: "$lookup", Value: bson.M{"from": uname.UserProfile, "localField": "SUID", "foreignField": "SUID", "as": "profile"}}},
		{{Key: "$unwind", Value: "$profile"}},
		{{Key: "$match", Value: bson.M{"profile.backgroundType": penum.ProfileBackgroundType_ProfileBackgroundType_Photo, "$expr": bson.M{"$eq": bson.A{"$profile.favoritePhotoId", "$photoId"}}}}},
	}
	if err := collect(uname.UserPhoto, pipe, "assetId"); err != nil {
		return err
	}
	suids := []string{}
	for _, suid := range owners {
		if suid != "" {
			suids = append(suids, suid)
		}
	}
	if len(suids) == 0 {
		return nil
	}
	cur, err := depot.User.Collection(uname.UserPublic).Find(ctx, bson.M{"serverUserId": bson.M{"$in": suids}}, options.Find().SetProjection(bson.M{"serverUserId": 1, "publicUserId": 1}))
	if err != nil {
		return err
	}
	var users []struct {
		Server string `bson:"serverUserId"`
		Public string `bson:"publicUserId"`
	}
	if err = cur.All(ctx, &users); err != nil {
		return err
	}
	public := map[string]string{}
	for _, u := range users {
		public[u.Server] = u.Public
	}

	var names []string
	for id, suid := range owners {
		if pid := public[suid]; pid != "" {
			name := "Photo/" + pid + "/" + id

			names = append(names, name, name+"_t")
			out[id] = SocialPhotoImage{Name: name}
		}
	}
	if len(names) == 0 {
		return nil
	}
	meta, err := depot.User.Collection(uname.UserPhotoImageMetadata).Find(ctx, bson.M{"_id": bson.M{"$in": names}, "generation": bson.M{"$exists": true, "$ne": ""}})
	if err != nil {
		return err
	}
	var rows []*umodel.UserPhotoImageMetadata
	if err = meta.All(ctx, &rows); err != nil {
		return err
	}
	byName := make(map[string]*umodel.UserPhotoImageMetadata, len(rows))
	for _, r := range rows {
		if r.DownloadTokens != "" && r.ID == r.Name && public[r.SUID] == r.PublicUserId {
			r.DownloadTokens = r.SharedDownloadToken()
			byName[r.Name] = r
		}
	}
	for id, owner := range owners {
		image, ok := out[id]
		if !ok {
			continue
		}
		if m := byName[image.Name]; m != nil && m.SUID == owner {
			image.Original = m
		}
		if m := byName[image.Name+"_t"]; m != nil && m.SUID == owner {
			image.Thumbnail = m
		}
		out[id] = image
	}
	return nil
}
