package profile

import (
	"context"
	"errors"
	"go.mongodb.org/mongo-driver/v2/mongo"

	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"github.com/vertesan/solis-server/internal/db/transaction"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/server/rpc/servers/internal/viber"
)

func (s *ProfileServer) FindUser(ctx context.Context, req *papi.ProfileFindUserRequest) (*papi.ProfileFindUserResponse, error) {
	if req.GetUserId() == "" {
		return nil, viber.InvalidArgumentf("userId is required")
	}

	var response *papi.ProfileFindUserResponse
	err := transaction.WithTransaction(ctx, func(ctx context.Context) (any, error) {
		public, err := opuser.FindSocialPublic(ctx, req.UserId)
		if errors.Is(err, mongo.ErrNoDocuments) {
			public, err = opuser.FindUserPublic(ctx, req.UserId)
		}
		if errors.Is(err, mongo.ErrNoDocuments) {
			response = &papi.ProfileFindUserResponse{CommonResponse: viber.NewCommonResponse(nil)}
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		suid := public.ServerUserId
		rows, err := opuser.SocialProfiles(ctx, []string{suid})
		if err != nil {
			return nil, err
		}
		row := rows[suid]
		if row == nil {
			response = &papi.ProfileFindUserResponse{CommonResponse: viber.NewCommonResponse(nil)}
			return nil, nil
		}
		self, user, profile := viber.PublicProfileInfo(row), row.User, row.Profile
		gradeID, rank, err := profileHierarchyGrade(ctx, suid)
		if err != nil {
			return nil, err
		}
		response = &papi.ProfileFindUserResponse{
			UserId:                        suid,
			Name:                          user.GetName(),
			ManagerExp:                    user.GetManagerExp(),
			ManagerLevel:                  user.GetManagerLevel(),
			DivisionId:                    user.GetDivisionId(),
			GuildId:                       user.GetGuildId(),
			EmblemId:                      user.GetEmblemId(),
			FavoriteCard:                  self.GetFavoriteCard(),
			FavoritePhoto:                 self.GetFavoritePhoto(),
			FavoriteCharacterIds:          profile.GetFavoriteCharacterIds(),
			Message:                       profile.GetMessage(),
			BirthMonth:                    int32(profile.GetBirthMonth()),
			BirthDay:                      int32(profile.GetBirthDay()),
			BackgroundType:                profile.GetBackgroundType(),
			LayoutType:                    profile.GetLayoutType(),
			HierarchyCurrentDetailGradeId: gradeID,
			HierarchyCurrentRank:          rank,
			DecorationId:                  profile.GetDecorationId(),
			InformationType:               profile.GetInformationType(),
			ColorType:                     profile.GetColorType(),
			CommonResponse:                viber.NewCommonResponse(nil),
		}
		return nil, nil
	})
	if err != nil {
		return nil, viber.GameplayError(err)
	}
	return response, nil
}
