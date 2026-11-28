package viber

import (
	"context"
	"github.com/vertesan/solis-server/internal/db/store/opmaster"
	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/proto/ptransaction"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func BattleFormationCards(ctx context.Context, suid string, formation *LiveFormation) ([]*papi.LiveBattleCardInfo, error) {
	if formation == nil || len(formation.Positions) != 5 {
		return nil, FailedPreconditionf("battle deck requires five cards")
	}
	ids := make([]string, 0, 5)
	for _, pos := range formation.Positions {
		ids = append(ids, pos.GetCardId())
	}
	owned, err := opuser.FindBattleCards(ctx, suid, ids)
	if err != nil {
		return nil, err
	}
	byID := map[string]*ptransaction.UserCard{}
	for _, c := range owned {
		byID[c.CardId] = c
	}
	masters, err := opmaster.FindLiveCards(ctx, ids)
	if err != nil {
		return nil, err
	}
	characters := map[string]string{}
	var charIDs []string
	for _, m := range masters {
		characters[m.Id] = m.CharacterId
		charIDs = append(charIDs, m.CharacterId)
	}
	rows, err := opuser.FindBattleCharacters(ctx, suid, charIDs)
	if err != nil {
		return nil, err
	}
	chars := map[string]*ptransaction.UserCharacter{}
	for _, r := range rows {
		chars[r.CharacterId] = r
	}
	out := make([]*papi.LiveBattleCardInfo, 5)
	for _, pos := range formation.Positions {
		n := pos.GetPosition()
		c := byID[pos.GetCardId()]
		char := chars[characters[pos.GetCardId()]]
		if n < 1 || n > 5 || out[n-1] != nil || c == nil || char == nil {
			return nil, FailedPreconditionf("invalid battle deck position or ownership")
		}
		out[n-1] = &papi.LiveBattleCardInfo{Position: n, CardId: c.CardId, Level: c.Level, Rarity: c.Rarity, EvolutionLevel: c.EvolutionLevel, LightFanAmount: char.LightFanAmount, MiddleFanAmount: char.MiddleFanAmount, HeavyFanAmount: char.HeavyFanAmount}
	}
	return out, nil
}

// LoadBattleProfiles batches both public business cards and reads the master
// hierarchy grades once per duel. Ranking decks remain the ones used in battle.
func LoadBattleProfiles(ctx context.Context, ids []string) (map[string]*papi.AllProfileInfo, error) {
	profiles, err := LoadPublicProfiles(ctx, ids)
	if err != nil {
		return nil, err
	}
	all := map[string]*papi.AllProfileInfo{}
	grades, err := opmaster.FindAllHierarchyDetailGrades(ctx)
	if err != nil {
		return nil, err
	}
	for _, suid := range ids {
		if profiles[suid] == nil {
			return nil, status.Error(codes.NotFound, "battle player no longer exists")
		}
		h, err := opuser.FindUserHierarchy(ctx, suid)
		if err != nil {
			return nil, err
		}
		points, err := HierarchyTotalPoint(h)
		if err != nil {
			return nil, err
		}
		hrank, err := DivisionRank(ctx, opuser.HierarchyBoard, "", suid, points)
		if err != nil {
			return nil, err
		}
		grade, err := ResolveHierarchyDetailGrade(grades, points, hrank)
		if err != nil {
			return nil, err
		}
		all[suid] = &papi.AllProfileInfo{Profile: profiles[suid], Hierarchy: &papi.HierarchyProfileInfo{DetailGradeId: grade.Id, Rank: hrank}}
	}
	return all, nil
}
