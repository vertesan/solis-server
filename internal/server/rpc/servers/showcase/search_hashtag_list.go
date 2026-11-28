package showcase

import (
	"context"
	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"github.com/vertesan/solis-server/internal/db/transaction"
	"go.mongodb.org/mongo-driver/v2/bson"
	"slices"

	"github.com/vertesan/solis-server/internal/db/store/opmaster"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/proto/pmaster"
	"github.com/vertesan/solis-server/internal/server/rpc/servers/internal/viber"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func (s *ShowcaseServer) SearchHashtagList(ctx context.Context, req *papi.ShowcaseSearchHashtagListRequest) (*papi.ShowcaseSearchHashtagListResponse, error) {
	if req.GetHashtagId() == "" {
		return nil, viber.InvalidArgumentf("hashtagId is required")
	}
	hashtags, err := opmaster.FindAllShowcaseHashtags(ctx)
	if err != nil {
		return nil, viber.GameplayError(err)
	}
	if !slices.ContainsFunc(hashtags, func(value *pmaster.ShowcaseHashtag) bool {
		return value.GetId() == req.GetHashtagId()
	}) {
		return nil, status.Error(codes.NotFound, "showcase hashtag was not found")
	}
	viewer := viber.GetSuid(ctx).String()
	var response *papi.ShowcaseSearchHashtagListResponse
	err = transaction.WithTransaction(ctx, func(ctx context.Context) (any, error) {
		if err := opuser.LockSocialAccounts(ctx, viewer); err != nil {
			return nil, err
		}
		var after bson.ObjectID
		if !req.IsHead {
			after, err = opuser.ShowcaseSearchCursor(ctx, viewer, req.HashtagId)
			if err != nil {
				return nil, err
			}
		}
		rows, err := opuser.SearchOpenShowcases(ctx, viewer, req.HashtagId, nil, nil, after, showcasePageSize+1)
		if err != nil {
			return nil, err
		}
		end := len(rows) <= showcasePageSize
		if !end {
			rows = rows[:showcasePageSize]
		}
		if len(rows) > 0 {
			after = rows[len(rows)-1].ID
		}
		if err := opuser.SaveShowcaseCursor(ctx, viewer, req.HashtagId, after); err != nil {
			return nil, err
		}
		infos, err := projectShowcases(ctx, viewer, rows)
		if err != nil {
			return nil, err
		}
		response = &papi.ShowcaseSearchHashtagListResponse{ShowcaseInfos: infos, TermInfo: currentShowcaseTermInfo(), IsEndHashtagSearchList: end, IsAlwaysEmpty: len(rows) == 0 && after.IsZero(), CommonResponse: viber.NewCommonResponse(nil)}
		return nil, nil
	})
	if err != nil {
		return nil, viber.GameplayError(err)
	}
	return response, nil
}
