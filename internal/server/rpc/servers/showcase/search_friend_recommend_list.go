package showcase

import (
	"context"

	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/server/rpc/servers/internal/viber"
)

func (s *ShowcaseServer) SearchFriendRecommendList(ctx context.Context, _ *papi.Empty) (*papi.ShowcaseSearchFriendRecommendListResponse, error) {
	viewer := viber.GetSuid(ctx).String()
	rows, err := galleryRows(ctx, viewer, true)
	if err != nil {
		return nil, err
	}
	infos, err := projectShowcases(ctx, viewer, rows)
	if err != nil {
		return nil, err
	}
	return &papi.ShowcaseSearchFriendRecommendListResponse{
		ShowcaseInfos:  infos,
		TermInfo:       currentShowcaseTermInfo(),
		CommonResponse: viber.NewCommonResponse(nil),
	}, nil
}
