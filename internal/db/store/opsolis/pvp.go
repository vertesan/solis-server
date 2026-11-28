package opsolis

import (
	"context"
	"errors"

	"github.com/vertesan/solis-server/internal/db/internal/depot"
	"github.com/vertesan/solis-server/internal/db/model/solis/smodel"
	"github.com/vertesan/solis-server/internal/db/model/solis/sname"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// Insert the reserved battle once in level 1, preserving an existing edited definition.
func InsertPvpBattleIfAbsent(ctx context.Context, b *smodel.PvpBattle) error {
	if err := b.Validate(); err != nil {
		return err
	}
	_, err := depot.Solis.Collection(sname.PvpBattleCatalog).UpdateOne(ctx, bson.M{"_id": b.ID}, bson.M{"$setOnInsert": b}, options.UpdateOne().SetUpsert(true))
	return err
}
func FindPvpBattle(ctx context.Context, id string) (*smodel.PvpBattle, error) {
	var b smodel.PvpBattle
	if err := depot.Solis.Collection(sname.PvpBattleCatalog).FindOne(ctx, bson.M{"_id": id}).Decode(&b); err != nil {
		return nil, err
	}
	return &b, b.Validate()
}
func ActivePvpBattle(ctx context.Context, now int64) (*smodel.PvpBattle, error) {
	var b smodel.PvpBattle
	// The protocol exposes one active slot. An explicitly scheduled event
	// takes precedence, followed by the optional administrator-owned permanent entry.
	err := depot.Solis.Collection(sname.PvpBattleCatalog).FindOne(ctx, bson.M{"season.startTime": bson.M{"$lte": now}, "season.endTime": bson.M{"$gte": now}}, options.FindOne().SetSort(bson.D{{Key: "permanent", Value: 1}, {Key: "season.startTime", Value: -1}, {Key: "_id", Value: 1}})).Decode(&b)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &b, b.Validate()
}
func DeletePvpBattle(ctx context.Context, id string) error {
	_, err := depot.Solis.Collection(sname.PvpBattleCatalog).DeleteOne(ctx, bson.M{"_id": id})
	return err
}
