package opsolis

import (
	"context"
	"github.com/vertesan/solis-server/internal/db/internal/depot"
	"github.com/vertesan/solis-server/internal/db/model/solis/smodel"
	"github.com/vertesan/solis-server/internal/db/model/solis/sname"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

func FindGvgMatches(ctx context.Context, ids []string) (map[string]*smodel.GvgMatch, error) {
	c, err := depot.Solis.Collection(sname.GvgMatch).Find(ctx, bson.M{"_id": bson.M{"$in": ids}})
	if err != nil {
		return nil, err
	}
	var rows []*smodel.GvgMatch
	if err = c.All(ctx, &rows); err != nil {
		return nil, err
	}
	out := make(map[string]*smodel.GvgMatch, len(rows))
	for _, row := range rows {
		out[row.ID] = row
	}
	return out, nil
}
func SaveGvgMatch(ctx context.Context, row *smodel.GvgMatch) error {
	_, err := depot.Solis.Collection(sname.GvgMatch).ReplaceOne(ctx, bson.M{"_id": row.ID}, row, options.Replace().SetUpsert(true))
	return err
}

// ForgetGvgUser erases per-player MVP references while preserving anonymous
// guild score totals. A later account with a reused SUID cannot inherit them.
func ForgetGvgUser(ctx context.Context, suid string) error {
	if suid == "" {
		return nil
	}
	c := depot.Solis.Collection(sname.GvgMatch)
	for _, side := range []string{"A", "B"} {
		_, err := c.UpdateMany(ctx, bson.M{"mvpSuid" + side: suid}, bson.M{"$unset": bson.M{"mvpSuid" + side: "", "mvp" + side: ""}})
		if err != nil {
			return err
		}
	}
	return nil
}
func EnsureGvgIndexes(ctx context.Context) error {
	_, err := depot.Solis.Collection(sname.GvgMatch).Indexes().CreateMany(ctx, []mongo.IndexModel{
		{Keys: bson.D{{Key: "mvpSuidA", Value: 1}}, Options: options.Index().SetSparse(true)},
		{Keys: bson.D{{Key: "mvpSuidB", Value: 1}}, Options: options.Index().SetSparse(true)},
	})
	return err
}
