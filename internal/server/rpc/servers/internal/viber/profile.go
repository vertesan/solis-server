package viber

import (
	"cmp"
	"context"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"slices"

	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/proto/penum"
)

func LoadSelfProfileInfo(ctx context.Context, suid string) (*papi.ProfileInfo, error) {
	rows, err := LoadPublicProfiles(ctx, []string{suid})
	if err != nil {
		return nil, err
	}
	if rows[suid] == nil {
		return nil, mongo.ErrNoDocuments
	}
	return rows[suid], nil
}

func LoadPublicProfiles(ctx context.Context, ids []string) (map[string]*papi.ProfileInfo, error) {
	rows, err := opuser.SocialProfiles(ctx, ids)
	if err != nil {
		return nil, err
	}
	result := make(map[string]*papi.ProfileInfo, len(rows))
	for id, r := range rows {
		result[id] = PublicProfileInfo(r)
	}
	return result, nil
}

func SortedProfiles(ctx context.Context, ids []string) ([]*papi.ProfileInfo, error) {
	rows, err := LoadPublicProfiles(ctx, ids)
	if err != nil {
		return nil, err
	}
	result := make([]*papi.ProfileInfo, 0, len(rows))
	for _, p := range rows {
		result = append(result, p)
	}
	slices.SortFunc(result, func(a, b *papi.ProfileInfo) int {
		return cmp.Or(cmp.Compare(b.LastLoginTime, a.LastLoginTime), cmp.Compare(a.UserId, b.UserId))
	})
	return result, nil
}

func PublicProfileInfo(row *opuser.SocialProfile) *papi.ProfileInfo {
	user, public, profile := row.User, row.Public, row.Profile
	info := &papi.ProfileInfo{
		UserId:               public.GetPublicUserId(),
		Name:                 user.GetName(),
		ManagerExp:           user.GetManagerExp(),
		ManagerLevel:         user.GetManagerLevel(),
		EmblemId:             user.GetEmblemId(),
		FavoriteCharacterIds: append([]string(nil), profile.GetFavoriteCharacterIds()...),
		BackgroundType:       profile.GetBackgroundType(),
		LayoutType:           profile.GetLayoutType(),
		LastLoginTime:        user.GetLastLoginTime(),
		DecorationId:         profile.GetDecorationId(),
		InformationType:      profile.GetInformationType(),
		ColorType:            profile.GetColorType(),
	}
	if card := row.FavoriteCard; card != nil && profile.BackgroundType == penum.ProfileBackgroundType_ProfileBackgroundType_Card {
		info.FavoriteCard = &papi.FavoriteCardInfo{CardId: card.CardId, Rarity: card.Rarity, DisplayType: profile.FavoriteCardDisplayType, EvolutionLevel: card.EvolutionLevel}
	}
	if photo := row.Photo; photo != nil && profile.BackgroundType == penum.ProfileBackgroundType_ProfileBackgroundType_Photo {
		info.FavoritePhoto = &papi.FavoritePhotoInfo{PhotoId: photo.PhotoId, AssetId: photo.AssetId, ImageType: photo.ImageType}
	}
	if card := row.BuddyCard; card != nil {
		info.BuddyCardInfo = &papi.BuddyCardInfo{CardId: card.CardId, Rarity: card.Rarity, Level: card.Level, EvolutionLevel: card.EvolutionLevel}
	}
	return info
}
