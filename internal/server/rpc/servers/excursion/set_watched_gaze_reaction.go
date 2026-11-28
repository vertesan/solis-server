package excursion

import (
	"context"
	"errors"
	"slices"

	"github.com/vertesan/solis-server/internal/db/store/opmaster"
	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"github.com/vertesan/solis-server/internal/db/transaction"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/proto/pmaster"
	"github.com/vertesan/solis-server/internal/proto/ptransaction"
	"github.com/vertesan/solis-server/internal/server/rpc/servers/internal/viber"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func (s *ExcursionServer) SetWatchedGazeReaction(ctx context.Context, req *papi.ExcursionSetWatchedGazeReactionRequest) (*papi.ExcursionSetWatchedGazeReactionResponse, error) {
	if req.GetCharacterId() == "" || req.GetExcursionPlaceId() == "" || req.GetNumber() <= 0 {
		return nil, viber.InvalidArgumentf("characterId, excursionPlaceId and a positive reaction number are required")
	}
	suid := viber.GetSuid(ctx).String()
	var response *papi.ExcursionSetWatchedGazeReactionResponse
	err := transaction.WithTransaction(ctx, func(ctx context.Context) (any, error) {
		if err := requireExcursionUnlocked(ctx, suid); err != nil {
			return nil, err
		}
		if _, err := opuser.FindUserCharacter(ctx, suid, req.CharacterId); err != nil {
			if errors.Is(err, mongo.ErrNoDocuments) {
				return nil, status.Error(codes.PermissionDenied, "character is not owned")
			}
			return nil, err
		}
		reaction, err := opmaster.FindExcursionGazeReaction(ctx, req.CharacterId, req.ExcursionPlaceId, req.Number)
		if errors.Is(err, mongo.ErrNoDocuments) {
			return nil, viber.InvalidArgumentf("unknown gaze reaction")
		}
		if err != nil {
			return nil, err
		}
		// This RPC carries no outfit. A costume-specific reaction needs at
		// least one eligible outfit in the player's wardrobe.
		if len(reaction.UnlockCostumeIds)+len(reaction.UnlockNotCostumeIds) > 0 {
			if err := requireReactionCostume(ctx, suid, reaction); err != nil {
				return nil, err
			}
		}
		updated := &papi.UpdatedData{}
		if err := recordWatchedReaction(ctx, suid, reaction, updated); err != nil {
			return nil, err
		}
		response = &papi.ExcursionSetWatchedGazeReactionResponse{CommonResponse: viber.NewCommonResponse(updated)}
		return nil, nil
	})
	if err != nil {
		return nil, viber.GameplayError(err)
	}
	return response, nil
}

func requireReactionCostume(ctx context.Context, suid string, reaction *pmaster.ExcursionGazeReaction) error {
	owned, err := opuser.FindAllUserCostumes(ctx, suid)
	if err != nil {
		return err
	}
	var candidates []string
	for _, costume := range owned {
		if excursionReactionAvailable(reaction, costume.CostumeId) {
			candidates = append(candidates, costume.CostumeId)
		}
	}
	costumes, err := opmaster.FindCostumes(ctx, candidates)
	if err != nil {
		return err
	}
	place, err := opmaster.FindExcursionPlace(ctx, reaction.ExcursionPlaceId)
	if err != nil {
		return err
	}
	for _, costume := range costumes {
		if costume.CharacterId == reaction.CharacterId && !slices.Contains(place.NotWearableCostumeTypeIds, costume.CostumeTypeId) {
			return nil
		}
	}
	return status.Error(codes.PermissionDenied, "gaze reaction requires an eligible costume")
}

func recordWatchedReaction(ctx context.Context, suid string, reaction *pmaster.ExcursionGazeReaction, updated *papi.UpdatedData) error {
	number := int64(reaction.Number)
	_, err := opuser.FindUserExcursionGazeReaction(ctx, suid, reaction.CharacterId, reaction.ExcursionPlaceId, number)
	if !errors.Is(err, mongo.ErrNoDocuments) {
		return err
	}
	watched := &ptransaction.UserExcursionGazeReaction{
		CharacterId: reaction.CharacterId, ExcursionPlaceId: reaction.ExcursionPlaceId, GazeReactionNumber: number,
	}
	if err := opuser.UpsertUserExcursionGazeReaction(ctx, suid, watched); err != nil {
		return err
	}
	updated.ExcursionGazeReactions = append(updated.ExcursionGazeReactions, watched)
	return nil
}
