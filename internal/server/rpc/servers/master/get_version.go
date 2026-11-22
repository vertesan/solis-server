package master

import (
	"context"

	"github.com/vertesan/solis-server/internal/makino/masterdata"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func (s *MasterServer) GetVersion(context.Context, *papi.MasterGetVersionRequest) (*papi.MasterGetVersionResponse, error) {
	version := masterdata.Current().Version()
	if version == "" {
		return nil, status.Error(codes.Unavailable, "master snapshot is not ready")
	}
	return &papi.MasterGetVersionResponse{Version: version}, nil
}
