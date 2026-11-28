package showcase

import (
	"context"

	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/server/rpc/servers/internal/viber"
)

func (s *ShowcaseServer) GalleryTop(ctx context.Context, _ *papi.Empty) (*papi.ShowcaseGalleryTopResponse, error) {
	viewer := viber.GetSuid(ctx).String()
	rows, err := galleryRows(ctx, viewer, false)
	if err != nil {
		return nil, err
	}
	infos, err := projectShowcases(ctx, viewer, rows)
	if err != nil {
		return nil, err
	}
	return &papi.ShowcaseGalleryTopResponse{
		ShowcaseInfos:  infos,
		TermInfo:       currentShowcaseTermInfo(),
		CommonResponse: viber.NewCommonResponse(nil),
	}, nil
}
