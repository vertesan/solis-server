package profile

import (
	"context"
	"github.com/vertesan/solis-server/internal/db/store/opuser"

	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/server/rpc/servers/internal/viber"
)

func (s *ProfileServer) Top(ctx context.Context, _ *papi.Empty) (*papi.ProfileTopResponse, error) {
	suid := viber.GetSuid(ctx).String()
	gradeID, rank, err := profileHierarchyGrade(ctx, suid)
	if err != nil {
		return nil, viber.GameplayError(err)
	}
	ids, err := opuser.FriendIDs(ctx, suid, opuser.Friends)
	if err != nil {
		return nil, err
	}
	profiles, err := viber.SortedProfiles(ctx, ids)
	if err != nil {
		return nil, err
	}
	return &papi.ProfileTopResponse{
		HierarchyCurrentDetailGradeId: gradeID,
		HierarchyCurrentRank:          rank,
		FriendProfiles:                profiles,
		CommonResponse:                viber.NewCommonResponse(nil),
	}, nil
}
