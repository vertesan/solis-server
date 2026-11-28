package opsolis

import (
	"context"
	"github.com/vertesan/solis-server/internal/db/internal/depot"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// The division achievement survives its first achiever leaving the game.
// Only a current public profile is ever rendered to clients.
const HierarchyFirstCollection = "hierarchyDivisionFirst"

func RecordHierarchyFirst(ctx context.Context, division, reward, suid string) error {
	id := bson.D{{Key: "division", Value: division}, {Key: "reward", Value: reward}}
	_, err := depot.Solis.Collection(HierarchyFirstCollection).UpdateOne(ctx, bson.M{"_id": id}, bson.M{"$setOnInsert": bson.M{"division": division, "reward": reward, "SUID": suid}}, options.UpdateOne().SetUpsert(true))
	return err
}
func HierarchyFirsts(ctx context.Context, division string) (map[string]string, error) {
	cur, err := depot.Solis.Collection(HierarchyFirstCollection).Find(ctx, bson.M{"division": division})
	if err != nil {
		return nil, err
	}
	defer cur.Close(ctx)
	m := map[string]string{}
	for cur.Next(ctx) {
		var r struct {
			Reward string `bson:"reward"`
			SUID   string `bson:"SUID"`
		}
		if err := cur.Decode(&r); err != nil {
			return nil, err
		}
		m[r.Reward] = r.SUID
	}
	return m, cur.Err()
}
