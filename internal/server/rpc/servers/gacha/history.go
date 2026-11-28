package gacha

import (
	"context"
	"errors"
	"maps"
	"slices"

	"github.com/vertesan/solis-server/internal/db/model/solis/smodel"
	"github.com/vertesan/solis-server/internal/db/store/opmaster"
	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/proto/penum"
	"github.com/vertesan/solis-server/internal/server/rpc/servers/internal/viber"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func (s *GachaServer) History(ctx context.Context, req *papi.GachaHistoryRequest) (*papi.GachaHistoryResponse, error) {
	if req.GetGachaType() == penum.GachaType_GachaType_Unknown {
		return nil, status.Error(codes.InvalidArgument, "gachaType is required")
	}
	history, err := opuser.FindUserGachaHistory(ctx, viber.GetSuid(ctx).String(), req.GetGachaType())
	if err != nil {
		if errors.Is(err, mongo.ErrNoDocuments) {
			return &papi.GachaHistoryResponse{Histories: []*papi.GachaHistory{}, CommonResponse: viber.NewCommonResponse(nil)}, nil
		}
		return nil, err
	}
	if err := resolveRetiredSelectHistory(ctx, history.Histories); err != nil {
		return nil, err
	}
	return &papi.GachaHistoryResponse{
		Histories:      history.Histories,
		CommonResponse: viber.NewCommonResponse(nil),
	}, nil
}

// History rows are decoded for this response only. The original draw record
// retains its banner ID and timestamp in storage and in account backups.
func resolveRetiredSelectHistory(ctx context.Context, rows []*papi.GachaHistory) error {
	characterByCard := map[string]string{}
	for _, row := range rows {
		if row.GetGachaId() == smodel.PermanentSelectGachaID && row.GetResourceType() == penum.ResourceType_ResourceType_Card && row.GetResourceId() != "" {
			characterByCard[row.ResourceId] = ""
		}
	}
	if len(characterByCard) == 0 {
		return nil
	}
	banners, err := opmaster.ExistingGachaIDs(ctx, append(smodel.PermanentSelectGachaIDs(), smodel.PermanentSelectGachaID))
	if err != nil {
		return err
	}
	if len(banners) == 0 || slices.Contains(banners, smodel.PermanentSelectGachaID) {
		return nil
	}
	// Native backups may predate the current history length limit.
	bannerByCharacter := map[string]string{}
	for ids := range slices.Chunk(slices.Collect(maps.Keys(characterByCard)), gachaHistoryLimit) {
		cards, err := opmaster.FindLiveCards(ctx, ids)
		if err != nil {
			return err
		}
		for _, card := range cards {
			characterByCard[card.Id] = card.CharacterId
			bannerByCharacter[card.CharacterId] = ""
		}
	}
	for ids := range slices.Chunk(slices.Collect(maps.Keys(bannerByCharacter)), gachaHistoryLimit) {
		characters, err := opmaster.FindCharactersByIds(ctx, ids)
		if err != nil {
			return err
		}
		for _, character := range characters {
			id := smodel.PermanentSelectGachaForGroup(character.CharacterGroupId)
			if slices.Contains(banners, id) {
				bannerByCharacter[character.Id] = id
			}
		}
	}
	for _, row := range rows {
		if row.GetGachaId() == smodel.PermanentSelectGachaID && row.GetResourceType() == penum.ResourceType_ResourceType_Card {
			if id := bannerByCharacter[characterByCard[row.ResourceId]]; id != "" {
				row.GachaId = id
			}
		}
	}
	return nil
}
