package migration

import (
	"context"
	"fmt"
	"github.com/vertesan/solis-server/internal/db/internal/depot"
	"github.com/vertesan/solis-server/internal/db/model/user/uname"
	"github.com/vertesan/solis-server/internal/db/store/opmaster"
	"github.com/vertesan/solis-server/internal/db/store/opsolis"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"slices"
)

// Old releases recorded personal best grades and reward receipts but no first
// achiever. Use the earliest recorded progress among eligible legacy accounts.
// New achievements use the winning transaction's immutable first-writer record.
func backfillHierarchyFirsts(ctx context.Context) error {
	grades, err := opmaster.FindAllHierarchyDetailGrades(ctx)
	if err != nil {
		return err
	}
	rewards, err := opmaster.FindAllHierarchyDivisionRewards(ctx)
	if err != nil {
		return err
	}
	if len(rewards) == 0 {
		return nil
	}
	points := map[string]int64{}
	for _, g := range grades {
		points[g.Id] = g.RequiredHierarchyPoint
	}
	cur, err := depot.User.Collection(uname.UserHierarchy).Find(ctx, bson.M{"rankDivision": bson.M{"$gt": ""}}, options.Find().SetProjection(bson.M{"SUID": 1, "rankDivision": 1, "bestDetailGradeId": 1, "receivedDivisionRewardIds": 1}).SetSort(bson.D{{Key: "currentPointUpdateDatetime", Value: 1}, {Key: "SUID", Value: 1}}).SetAllowDiskUse(true).SetBatchSize(128))
	if err != nil {
		return err
	}
	defer cur.Close(ctx)
	seen := map[[2]string]bool{}
	receipts := map[[2]string]bool{}
	for cur.Next(ctx) {
		var row struct {
			SUID     string   `bson:"SUID"`
			Division string   `bson:"rankDivision"`
			Grade    string   `bson:"bestDetailGradeId"`
			Received []string `bson:"receivedDivisionRewardIds"`
		}
		if err := cur.Decode(&row); err != nil {
			return err
		}
		for _, reward := range rewards {
			key := [2]string{row.Division, reward.Id}
			if seen[key] {
				continue
			}
			achieved, ok := points[row.Grade]
			threshold, valid := points[reward.DetailGradeId]
			if !valid {
				return fmt.Errorf("unknown division reward grade %q", reward.DetailGradeId)
			}
			if slices.Contains(row.Received, reward.Id) {
				receipts[key] = true
			}
			if !ok || achieved < threshold {
				continue
			}
			if err := opsolis.RecordHierarchyFirst(ctx, row.Division, reward.Id, row.SUID); err != nil {
				return err
			}
			seen[key] = true
		}
	}
	if err := cur.Err(); err != nil {
		return err
	}
	// A receipt proves the group unlocked the reward, but cannot identify its achiever.
	for key := range receipts {
		if !seen[key] {
			if err := opsolis.RecordHierarchyFirst(ctx, key[0], key[1], ""); err != nil {
				return err
			}
		}
	}
	return nil
}
