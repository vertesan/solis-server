package quest

import (
	"context"
	"github.com/vertesan/solis-server/internal/proto/penum"
	"slices"

	"github.com/vertesan/solis-server/internal/db/store/opmaster"
	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"github.com/vertesan/solis-server/internal/db/transaction"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/proto/pmaster"
	"github.com/vertesan/solis-server/internal/proto/ptransaction"
	"github.com/vertesan/solis-server/internal/server/rpc/servers/internal/viber"
)

func (s *QuestServer) ListAsset(ctx context.Context, req *papi.QuestListAssetRequest) (*papi.QuestListAssetResponse, error) {
	if req.GetDeckNumber() <= 0 {
		return nil, viber.InvalidArgumentf("a saved deck number is required")
	}

	suid := viber.GetSuid(ctx).String()
	var assets []*papi.LiveCharacterAssetInfo
	err := transaction.WithTransaction(ctx, func(ctx context.Context) (any, error) {
		var quest *pmaster.Quest
		if req.GetQuestId() != "" {
			var err error
			quest, err = opmaster.FindQuest(ctx, req.GetQuestId())
			if err != nil {
				return nil, err
			}
		}
		formation, err := viber.LoadLiveFormation(ctx, suid, req.DeckNumber)
		if err != nil {
			return nil, err
		}
		formation, err = viber.PrepareBuddyFormation(ctx, suid, formation, req.UserBuddyDeckPositions, req.BuddyDeckName)
		if err != nil {
			return nil, err
		}
		if formation.Buddy != nil {
			var typ penum.AreaType
			if quest != nil {
				area, err := opmaster.FindArea(ctx, quest.AreaId)
				if err != nil {
					return nil, err
				}
				typ = area.Type
			}
			if err := viber.CheckBuddyQuestArea(ctx, suid, typ); err != nil {
				return nil, err
			}
		}
		positions := formation.Positions
		slices.SortFunc(positions, func(a, b *ptransaction.UserDeckPosition) int {
			return int(a.GetPosition() - b.GetPosition())
		})
		characters, err := opuser.FindAllUserCharacters(ctx, suid)
		if err != nil {
			return nil, err
		}
		if b := formation.Buddy; b != nil && !slices.ContainsFunc(characters, func(c *ptransaction.UserCharacter) bool { return c.CharacterId == b.Character.CharacterId }) {
			characters = append(characters, b.Character)
		}
		cardCharacters := make([]string, len(positions))
		for index, position := range positions {
			owner := suid
			if b := formation.Buddy; b != nil && b.Position == position.Position {
				owner = b.Owner
			}
			card, err := opuser.FindUserCard(ctx, owner, position.GetCardId())
			if err != nil {
				return nil, err
			}
			master, err := opmaster.FindCard(ctx, card.GetCardId())
			if err != nil {
				return nil, err
			}
			cardCharacters[index] = master.GetCharacterId()
		}
		assets, err = viber.LiveDeckCharacterAssets(ctx, positions, cardCharacters, characters, nil)
		if err != nil {
			return nil, err
		}
		// Dream prefetches its saved deck with no master quest ID. In that
		// case only the deck's appearances are known; do not invent a quest
		// or append music-specific extra performers.
		if quest == nil {
			return nil, nil
		}
		music, err := opmaster.FindMusic(ctx, quest.GetMusicId())
		if err != nil {
			return nil, err
		}
		// Partial editing units still prefetch only their occupied scoring slots.
		// Cosmetic extras belong to a complete five-card live unit.
		if len(assets) == 5 && music.GetDisplayCharacterAmount() > 5 {
			extras, err := viber.PrepareExtraLiveAppearances(ctx, suid, music, characters, nil, assets)
			if err != nil {
				return nil, err
			}
			for _, extra := range extras {
				assets = append(assets, &papi.LiveCharacterAssetInfo{CharacterId: extra.GetCharacterId(), CostumeId: extra.GetCostumeId(), HairId: extra.GetHairId()})
			}
		}
		return nil, nil
	})
	if err != nil {
		return nil, viber.GameplayError(err)
	}
	return &papi.QuestListAssetResponse{CharacterAssets: assets, CommonResponse: viber.NewCommonResponse(nil)}, nil
}
