package showcase

import (
	"context"
	"errors"
	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"github.com/vertesan/solis-server/internal/db/transaction"
	"go.mongodb.org/mongo-driver/v2/mongo"

	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/server/rpc/servers/internal/viber"
)

func (s *ShowcaseServer) Display(ctx context.Context, req *papi.ShowcaseDisplayRequest) (*papi.ShowcaseDisplayResponse, error) {
	if req.GetUserId() == "" || req.GetNumber() <= 0 {
		return nil, viber.InvalidArgumentf("userId and number are required")
	}
	var response *papi.ShowcaseDisplayResponse
	err := transaction.WithTransaction(ctx, func(ctx context.Context) (any, error) {
		response = &papi.ShowcaseDisplayResponse{CommonResponse: viber.NewCommonResponse(nil)}
		owner, err := publicShowcaseOwner(ctx, req.UserId)
		if err != nil || owner == "" {
			return nil, err
		}
		c, err := opuser.FindUserShowcase(ctx, owner, req.Number)
		if errors.Is(err, mongo.ErrNoDocuments) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		if !c.IsOpen || c.ThumbnailAssetId == "" {
			return nil, nil
		}
		layout, err := opuser.FindUserShowcaseLayout(ctx, owner, req.Number)
		if errors.Is(err, mongo.ErrNoDocuments) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		infos, err := projectShowcases(ctx, viber.GetSuid(ctx).String(), []*opuser.ShowcaseView{{SUID: owner, Data: c}})
		if err != nil || len(infos) == 0 {
			return nil, err
		}
		response.IsViewable = true
		response.LayoutInfo = layout
		response.ShowcaseInfo = infos[0]
		return nil, nil
	})
	if err != nil {
		return nil, err
	}
	return response, nil
}
