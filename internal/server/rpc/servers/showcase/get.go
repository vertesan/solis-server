package showcase

import (
	"context"
	"github.com/vertesan/solis-server/internal/db/store/opuser"

	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/server/rpc/servers/internal/viber"
)

func (s *ShowcaseServer) Get(ctx context.Context, req *papi.ShowcaseGetRequest) (*papi.ShowcaseGetResponse, error) {
	if req.GetUserId() == "" {
		return nil, viber.InvalidArgumentf("userId is required")
	}
	owner, err := publicShowcaseOwner(ctx, req.UserId)
	if err != nil {
		return nil, err
	}
	var infos []*papi.ShowcaseInfo
	if owner != "" {
		cases, err := opuser.FindAllUserShowcases(ctx, owner)
		if err != nil {
			return nil, err
		}
		var rows []*opuser.ShowcaseView
		for _, c := range cases {
			if c.IsOpen && c.ThumbnailAssetId != "" {
				rows = append(rows, &opuser.ShowcaseView{SUID: owner, Data: c})
			}
		}
		infos, err = projectShowcases(ctx, viber.GetSuid(ctx).String(), rows)
		if err != nil {
			return nil, err
		}
	}
	return &papi.ShowcaseGetResponse{
		ShowcaseInfos:  infos,
		CommonResponse: viber.NewCommonResponse(nil),
	}, nil
}
