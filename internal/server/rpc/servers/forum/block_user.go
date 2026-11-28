package forum

import (
	"context"
	"github.com/vertesan/solis-server/internal/db/model/solis/smodel"
	"github.com/vertesan/solis-server/internal/db/store/opsolis"
	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/server/rpc/servers/internal/viber"
	"go.mongodb.org/mongo-driver/v2/bson"
	"time"
)

func (*ForumServer) BlockUser(ctx context.Context, r *papi.ForumBlockUserRequest) (*papi.ForumBlockUserResponse, error) {
	if r.GetUserId() == "" {
		return nil, viber.InvalidArgumentf("missing userId")
	}
	return forumRequest(ctx, true, func(ctx context.Context, suid string) (*papi.ForumBlockUserResponse, error) {
		target, err := opuser.FindSocialPublic(ctx, r.UserId)
		if err != nil {
			return nil, err
		}
		if target.ServerUserId == suid {
			return nil, viber.InvalidArgumentf("cannot block self")
		}
		if _, err := opuser.FindAndUpdateUser(ctx, target.ServerUserId, bson.M{"$inc": bson.M{"forumRevision": 1}}); err != nil {
			return nil, err
		}
		setting, err := settings(ctx)
		if err != nil {
			return nil, err
		}
		now := time.Now()
		exp := now.AddDate(0, 0, int(setting.ForumBlockDays))
		_, _, err = opsolis.SetForumEdge(ctx, &smodel.ForumEdge{ID: opsolis.EdgeKey(suid, "block", target.ServerUserId), Owner: suid, Target: target.ServerUserId, Kind: "block", Updated: now.UnixMilli(), Active: true, Expires: &exp})
		if err != nil {
			return nil, err
		}
		return &papi.ForumBlockUserResponse{CommonResponse: viber.NewCommonResponse(nil)}, nil
	})
}
