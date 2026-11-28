package friend

import (
	"context"
	"errors"
	"github.com/vertesan/solis-server/internal/db/store/opmaster"
	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"github.com/vertesan/solis-server/internal/db/transaction"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/proto/pmaster"
	"github.com/vertesan/solis-server/internal/server/rpc/servers/internal/viber"
	"github.com/vertesan/solis-server/internal/utils/config"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

func setting(ctx context.Context) (*pmaster.Setting, error) {
	id, err := config.GetGameSettingId()
	if err != nil {
		return nil, err
	}
	return opmaster.FindSetting(ctx, id)
}

func changeFriend(ctx context.Context, target string, change func(context.Context, string, string, *opuser.FriendEdge) error) error {
	self := viber.GetSuid(ctx).String()
	return transaction.WithTransaction(ctx, func(ctx context.Context) (any, error) {
		p, err := opuser.FindSocialPublic(ctx, target)
		if errors.Is(err, mongo.ErrNoDocuments) || err == nil && p.ServerUserId == self {
			return nil, change(ctx, self, "", nil)
		}
		if err != nil {
			return nil, err
		}
		if err := opuser.LockSocialAccounts(ctx, self, p.ServerUserId); err != nil {
			return nil, err
		}
		edge, err := opuser.FindFriendEdge(ctx, self, p.ServerUserId)
		if err != nil {
			return nil, err
		}
		return nil, change(ctx, self, p.ServerUserId, edge)
	})
}
func listed(ctx context.Context, kind opuser.FriendListKind) ([]*papi.ProfileInfo, error) {
	ids, err := opuser.FriendIDs(ctx, viber.GetSuid(ctx).String(), kind)
	if err != nil {
		return nil, err
	}
	return viber.SortedProfiles(ctx, ids)
}
