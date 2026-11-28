package opsolis

import (
	"context"
	"errors"
	"fmt"
	"github.com/vertesan/solis-server/internal/db/internal/depot"
	"github.com/vertesan/solis-server/internal/db/model/solis/smodel"
	"github.com/vertesan/solis-server/internal/db/model/solis/sname"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"slices"
	"time"
)

func EnsureForumIndexes(ctx context.Context) error {
	groups := map[string][]mongo.IndexModel{
		sname.ForumThread: {{Keys: bson.D{{Key: "updated", Value: -1}, {Key: "_id", Value: 1}}}, {Keys: bson.D{{Key: "author", Value: 1}}}},
		sname.ForumReply:  {{Keys: bson.D{{Key: "threadId", Value: 1}, {Key: "number", Value: 1}}, Options: options.Index().SetUnique(true)}, {Keys: bson.D{{Key: "author", Value: 1}}}},
		sname.ForumEdge:   {{Keys: bson.D{{Key: "owner", Value: 1}, {Key: "kind", Value: 1}, {Key: "active", Value: 1}, {Key: "updated", Value: -1}}}, {Keys: bson.D{{Key: "target", Value: 1}}}, {Keys: bson.D{{Key: "expires", Value: 1}}, Options: options.Index().SetExpireAfterSeconds(0)}},
	}
	for name, models := range groups {
		if _, err := depot.Solis.Collection(name).Indexes().CreateMany(ctx, models); err != nil {
			return fmt.Errorf("forum indexes: %w", err)
		}
	}
	return nil
}
func ForumThread(ctx context.Context, id string) (*smodel.ForumThread, error) {
	var t smodel.ForumThread
	err := depot.Solis.Collection(sname.ForumThread).FindOne(ctx, bson.M{"_id": id}).Decode(&t)
	return &t, err
}
func NewForumThread(ctx context.Context, t *smodel.ForumThread) error {
	_, err := depot.Solis.Collection(sname.ForumThread).InsertOne(ctx, t)
	return err
}
func NewForumReply(ctx context.Context, t *smodel.ForumThread, r *smodel.ForumReply) error {
	// Reserving the sequence in the transaction serializes concurrent replies
	// and rolls back both the count and message when any later check fails.
	result, err := depot.Solis.Collection(sname.ForumThread).UpdateOne(ctx, bson.M{"_id": t.ID, "replies": t.Replies}, bson.M{"$inc": bson.M{"replies": 1}, "$set": bson.M{"updated": r.Created}})
	if err != nil {
		return err
	}
	if result.MatchedCount == 0 {
		return mongo.ErrNoDocuments
	}
	r.Number = t.Replies + 1
	_, err = depot.Solis.Collection(sname.ForumReply).InsertOne(ctx, r)
	return err
}
func ForumThreads(ctx context.Context, ids []string, limit int64) ([]*smodel.ForumThread, error) {
	f := bson.M{}
	if ids != nil {
		f["_id"] = bson.M{"$in": ids}
	}
	c, err := depot.Solis.Collection(sname.ForumThread).Find(ctx, f, options.Find().SetLimit(limit).SetSort(bson.D{{Key: "updated", Value: -1}, {Key: "_id", Value: 1}}))
	if err != nil {
		return nil, err
	}
	var rows []*smodel.ForumThread
	err = c.All(ctx, &rows)
	return rows, err
}
func ForumReply(ctx context.Context, id string, n int32) (*smodel.ForumReply, error) {
	var r smodel.ForumReply
	err := depot.Solis.Collection(sname.ForumReply).FindOne(ctx, bson.M{"threadId": id, "number": n}).Decode(&r)
	return &r, err
}
func ForumReplyPage(ctx context.Context, id string, minID, maxID int32, newest bool, limit int64) ([]*smodel.ForumReply, error) {
	order := 1
	if newest {
		order = -1
	}
	filter := bson.M{"threadId": id, "number": bson.M{"$gte": minID, "$lte": maxID}}
	c, err := depot.Solis.Collection(sname.ForumReply).Find(ctx, filter, options.Find().SetSort(bson.D{{Key: "number", Value: order}}).SetLimit(limit))
	if err != nil {
		return nil, err
	}
	var out []*smodel.ForumReply
	if err := c.All(ctx, &out); err != nil {
		return nil, err
	}
	if newest {
		slices.Reverse(out)
	}
	return out, nil
}
func EdgeKey(owner, kind, subject string) string  { return owner + ":" + kind + ":" + subject }
func ForumReplyKey(thread string, n int32) string { return fmt.Sprintf("%s:%d", thread, n) }
func ForumEdges(ctx context.Context, keys []string) (map[string]*smodel.ForumEdge, error) {
	c, err := depot.Solis.Collection(sname.ForumEdge).Find(ctx, bson.M{"_id": bson.M{"$in": keys}, "active": true, "$or": bson.A{bson.M{"expires": nil}, bson.M{"expires": bson.M{"$gt": time.Now()}}}})
	if err != nil {
		return nil, err
	}
	var rows []*smodel.ForumEdge
	if err = c.All(ctx, &rows); err != nil {
		return nil, err
	}
	out := map[string]*smodel.ForumEdge{}
	for _, r := range rows {
		out[r.ID] = r
	}
	return out, nil
}
func ForumBookmarks(ctx context.Context, owner string, limit int64) ([]string, error) {
	c, err := depot.Solis.Collection(sname.ForumEdge).Find(ctx, bson.M{"owner": owner, "kind": "pin", "active": true}, options.Find().SetLimit(limit).SetSort(bson.D{{Key: "updated", Value: -1}}))
	if err != nil {
		return nil, err
	}
	var rows []smodel.ForumEdge
	if err = c.All(ctx, &rows); err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(rows))
	for _, r := range rows {
		ids = append(ids, r.ThreadID)
	}
	return ids, nil
}
func SetForumEdge(ctx context.Context, edge *smodel.ForumEdge) (bool, bool, error) {
	c := depot.Solis.Collection(sname.ForumEdge)
	var prev smodel.ForumEdge
	err := c.FindOne(ctx, bson.M{"_id": edge.ID}).Decode(&prev)
	exists := err == nil
	if !exists && !errors.Is(err, mongo.ErrNoDocuments) {
		return false, false, err
	}
	if prev.Active == edge.Active && (edge.Expires == nil || prev.Expires != nil && prev.Expires.After(time.Now())) {
		return false, false, nil
	}
	_, err = c.ReplaceOne(ctx, bson.M{"_id": edge.ID}, edge, options.Replace().SetUpsert(true))
	return !exists, true, err
}
func AdjustForumReplyLikes(ctx context.Context, id string, n int32, delta int32) error {
	filter := bson.M{"threadId": id, "number": n, "deleted": false}
	if delta < 0 {
		filter["likes"] = bson.M{"$gt": 0}
	}
	_, err := depot.Solis.Collection(sname.ForumReply).UpdateOne(ctx, filter, bson.M{"$inc": bson.M{"likes": delta}})
	return err
}

// ForgetForumUser retains reply sequence numbers for stable pagination. Erase
// authored content and remove the account's reactions, pins and blocks.
func ForgetForumUser(ctx context.Context, suid string) error {
	c := depot.Solis.Collection(sname.ForumEdge)
	cur, err := c.Find(ctx, bson.M{"owner": suid, "kind": "like", "active": true})
	if err != nil {
		return err
	}
	defer cur.Close(ctx)
	var changes []mongo.WriteModel
	flush := func() error {
		if len(changes) == 0 {
			return nil
		}
		_, err := depot.Solis.Collection(sname.ForumReply).BulkWrite(ctx, changes)
		changes = changes[:0]
		return err
	}
	for cur.Next(ctx) {
		var edge smodel.ForumEdge
		if err := cur.Decode(&edge); err != nil {
			return err
		}
		changes = append(changes, mongo.NewUpdateOneModel().SetFilter(bson.M{"threadId": edge.ThreadID, "number": edge.Reply, "likes": bson.M{"$gt": 0}}).SetUpdate(bson.M{"$inc": bson.M{"likes": -1}}))
		if len(changes) == 128 {
			if err := flush(); err != nil {
				return err
			}
		}
	}
	if err := cur.Err(); err != nil {
		return err
	}
	if err := flush(); err != nil {
		return err
	}
	if _, err = c.DeleteMany(ctx, bson.M{"$or": bson.A{bson.M{"owner": suid}, bson.M{"target": suid}}}); err != nil {
		return err
	}
	if _, err = depot.Solis.Collection(sname.ForumReply).UpdateMany(ctx, bson.M{"author": suid}, bson.M{"$set": bson.M{"author": "", "content": "", "publicId": "", "name": "", "likes": 0, "deleted": true}}); err != nil {
		return err
	}
	_, err = depot.Solis.Collection(sname.ForumThread).UpdateMany(ctx, bson.M{"author": suid}, bson.M{"$set": bson.M{"author": "", "title": "削除済み"}})
	return err
}
