package opmaster

import (
	"context"
	"github.com/vertesan/solis-server/internal/db/model/master/mmodel"
	"github.com/vertesan/solis-server/internal/db/model/master/mname"
	"github.com/vertesan/solis-server/internal/db/store/opmaster/internal/mcommon"
	"github.com/vertesan/solis-server/internal/proto/pmaster"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

func FindInviteSetting(ctx context.Context) (*pmaster.InviteSetting, error) {
	return mcommon.FindOne[mmodel.InviteSetting, pmaster.InviteSetting](ctx, mname.InviteSetting, bson.M{}, options.FindOne().SetSort(bson.D{{Key: "Id", Value: 1}}))
}
func FindInviteHostRewards(ctx context.Context) ([]*pmaster.InviteHostReward, error) {
	return mcommon.FindMany[mmodel.InviteHostReward, pmaster.InviteHostReward](ctx, mname.InviteHostReward, bson.M{}, options.Find().SetSort(bson.D{{Key: "Id", Value: 1}}))
}
