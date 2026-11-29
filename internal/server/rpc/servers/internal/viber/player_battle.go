package viber

import (
	"context"
	"maps"
	"slices"

	"google.golang.org/protobuf/proto"

	"github.com/vertesan/solis-server/internal/db/store/opmaster"
	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"github.com/vertesan/solis-server/internal/makino/consts"
	"github.com/vertesan/solis-server/internal/makino/live"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/proto/pmaster"
	"github.com/vertesan/solis-server/internal/proto/ptransaction"
)

// BattleQuest maps server-side battle catalog fields into the live engine's quest representation.
func BattleQuest(q *papi.LiveBattleQuestInfo) *pmaster.Quest {
	// Competitive stages omit a difficulty field. Use one shared critical-rate
	// denominator for both human units; ordinary quest master difficulties are unchanged.
	return &pmaster.Quest{DifficultyLevel: 20, Id: q.Id, StageId: q.StageId, MusicId: q.MusicId, MusicChartPatternId: q.MusicChartPatternId,
		Position1AttributeType: q.Position1AttributeType, Position2AttributeType: q.Position2AttributeType, Position3AttributeType: q.Position3AttributeType, Position4AttributeType: q.Position4AttributeType, Position5AttributeType: q.Position5AttributeType,
		ActiveSkillWeightPermil: q.ActiveSkillWeightPermil, SpecialSkillWeightPermil: q.SpecialSkillWeightPermil, SkillStaminaWeightPermil: q.SkillStaminaWeightPermil, StaminaRecoveryWeightPermil: q.StaminaRecoveryWeightPermil,
		BeatDanceWeightPermil: q.BeatDanceWeightPermil, BeatVocalWeightPermil: q.BeatVocalWeightPermil, BeatVisualWeightPermil: q.BeatVisualWeightPermil,
		MaxCapacity: q.MaxCapacity, MentalThreshold: q.MentalThreshold, QuestPressureId: q.QuestPressureId, QuestCharacterAdvantageId: q.QuestCharacterAdvantageId, QuestAudienceAdvantageId: q.QuestAudienceAdvantageId, MoodType: q.MoodType, LiveBonusGroupId: q.LiveBonusGroupId, LiveSkipType: q.LiveSkipType}
}

func BattleFormationAssets(ctx context.Context, suid string, formation *LiveFormation) ([]*papi.LiveCharacterAssetInfo, error) {
	if formation == nil || len(formation.Positions) != 5 {
		return nil, FailedPreconditionf("battle requires five positions")
	}
	positions := slices.Clone(formation.Positions)
	slices.SortFunc(positions, func(a, b *ptransaction.UserDeckPosition) int { return int(a.GetPosition() - b.GetPosition()) })
	var ids []string
	for _, p := range positions {
		ids = append(ids, p.GetCardId())
	}
	owned, err := opuser.FindBattleCards(ctx, suid, ids)
	if err != nil {
		return nil, err
	}
	if len(owned) != 5 {
		return nil, FailedPreconditionf("battle deck contains an unavailable card")
	}
	masters, err := opmaster.FindLiveCards(ctx, ids)
	if err != nil {
		return nil, err
	}
	byID := make(map[string]string, len(masters))
	for _, c := range masters {
		byID[c.Id] = c.CharacterId
	}
	characters, err := opuser.FindAllUserCharacters(ctx, suid)
	if err != nil {
		return nil, err
	}
	for i, id := range ids {
		ids[i] = byID[id]
		if ids[i] == "" {
			return nil, FailedPreconditionf("battle card is unavailable")
		}
	}
	return LiveDeckCharacterAssets(ctx, positions, ids, characters, nil)
}

// PreparePlayerBattle prepares both human units using their own equipment, skills,
// character bonuses and fans. Audience allocation is shared between all ten cards.
func PreparePlayerBattle(ctx context.Context, quest *pmaster.Quest, seed uint64, selfSUID string, self *LiveFormation, otherSUID string, other *LiveFormation) (*live.Input, error) {
	if selfSUID == otherSUID {
		return nil, InvalidArgumentf("battle opponent must be another player")
	}
	first, err := PrepareBattleSide(ctx, quest, selfSUID, self)
	if err != nil {
		return nil, err
	}
	second, err := PrepareBattleSide(ctx, quest, otherSUID, other)
	if err != nil {
		return nil, err
	}
	return JoinBattleSides(first, second, seed)
}

// PrepareBattleSide resolves the owned equipment and skills once per song.
// League can reuse the manager's two prepared units across all daily opponents.
func PrepareBattleSide(ctx context.Context, quest *pmaster.Quest, suid string, formation *LiveFormation) (*live.Input, error) {
	return prepareLiveInput(ctx, suid, &papi.QuestStartRequest{DeckNumber: 1}, quest, 0, formation, nil)
}

// JoinBattleSides retains immutable master data. Only deck appearance, card
// numbering, and audience belong to this particular pair of players.
func JoinBattleSides(first, second *live.Input, seed uint64) (*live.Input, error) {
	in := *first
	in.Seed = seed
	left := proto.Clone(first.Users[0]).(*papi.LiveUserInfo)
	rival := proto.Clone(second.Users[0]).(*papi.LiveUserInfo)
	rival.Index = 2
	in.Cards = maps.Clone(first.Cards)
	for _, c := range rival.UserDeck.Cards {
		original := c.Index
		c.Index += 5
		in.Cards[c.Index] = second.Cards[original]
	}
	in.Users = []*papi.LiveUserInfo{left, rival}
	in.Skills = maps.Clone(first.Skills)
	maps.Copy(in.Skills, second.Skills)
	in.Efficacies = maps.Clone(first.Efficacies)
	maps.Copy(in.Efficacies, second.Efficacies)
	in.Targets = maps.Clone(first.Targets)
	maps.Copy(in.Targets, second.Targets)
	in.Triggers = maps.Clone(first.Triggers)
	maps.Copy(in.Triggers, second.Triggers)
	var actors []live.CardData
	var cards []*papi.LiveDeckCard
	for _, side := range in.Users {
		for _, c := range side.GetUserDeck().GetCards() {
			actors = append(actors, in.Cards[c.Index])
			cards = append(cards, c)
		}
	}
	audience, err := live.AllocateAudience(actors, in.Quest.MaxCapacity, in.Setting)
	if err != nil {
		return nil, err
	}
	for i, c := range cards {
		c.AudienceAmount = audience[i]
	}
	return &in, nil
}

// PrepareTrainingBattle uses the offered NPC roster on the current Venus Battle song.
func PrepareTrainingBattle(ctx context.Context, quest *pmaster.Quest, seed uint64, suid string, formation *LiveFormation, npc *papi.PvpOpponentInfo) (*live.Input, error) {
	roster := &papi.QuestOpponentInfo{Name: npc.Name, ManagerLevel: npc.ManagerLevel, CardInfos: npc.CardInfos}
	in, err := prepareLiveInput(ctx, suid, &papi.QuestStartRequest{DeckNumber: 1}, quest, seed, formation, roster)
	if err != nil {
		return nil, err
	}
	in.Users[1].UserId = npc.OpponentId
	in.Users[1].EmblemId = consts.InitialEmblemID
	in.Users[1].UserDeck.DeckName = npc.Name
	return in, nil
}
func TrainingBattleAssets(ctx context.Context, npc *papi.PvpOpponentInfo) ([]*papi.LiveCharacterAssetInfo, error) {
	ids := make([]string, 0, len(npc.CardInfos))
	for _, c := range npc.CardInfos {
		ids = append(ids, c.CardId)
	}
	cards, err := opmaster.FindLiveCards(ctx, ids)
	if err != nil {
		return nil, err
	}
	byCard := make(map[string]string, len(cards))
	var charIDs []string
	for _, c := range cards {
		byCard[c.Id] = c.CharacterId
		charIDs = append(charIDs, c.CharacterId)
	}
	characters, err := opmaster.FindCharactersByIds(ctx, charIDs)
	if err != nil {
		return nil, err
	}
	byChar := make(map[string]*pmaster.Character, len(characters))
	for _, c := range characters {
		byChar[c.Id] = c
	}
	assets := make([]*papi.LiveCharacterAssetInfo, 0, len(ids))
	for _, id := range ids {
		ch := byChar[byCard[id]]
		if ch == nil {
			return nil, FailedPreconditionf("missing NPC card or character %q", id)
		}
		a, err := npcCharacterAsset(ctx, ch)
		if err != nil {
			return nil, err
		}
		assets = append(assets, a)
	}
	return assets, nil
}
