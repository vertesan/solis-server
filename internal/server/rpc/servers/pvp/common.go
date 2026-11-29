package pvp

import (
	"context"
	"errors"
	"github.com/vertesan/solis-server/internal/makino/live"
	"time"

	"github.com/vertesan/solis-server/internal/db/model/solis/smodel"
	"github.com/vertesan/solis-server/internal/db/model/user/umodel"

	"github.com/vertesan/solis-server/internal/db/store/opsolis"
	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"github.com/vertesan/solis-server/internal/makino/competition"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/proto/penum"
	"github.com/vertesan/solis-server/internal/server/rpc/servers/internal/viber"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func participant(ctx context.Context, suid, requested string, now int64) (*umodel.PvpSeason, *smodel.PvpBattle, error) {
	battle, err := opsolis.ActivePvpBattle(ctx, now)
	if err != nil {
		return nil, nil, err
	}
	if battle == nil {
		return nil, nil, status.Error(codes.NotFound, "no active PvP battle")
	}
	season := battle.Season
	if requested != "" && requested != season.Id {
		return nil, nil, viber.FailedPreconditionf("PvP season changed")
	}
	if err := viber.RequireFunctionUnlocked(ctx, suid, penum.FunctionLockType_FunctionLockType_Pvp); err != nil {
		return nil, nil, err
	}
	row, err := opuser.FindPvpSeason(ctx, season.Id, suid)
	if errors.Is(err, mongo.ErrNoDocuments) {
		if err := opuser.LockSocialAccounts(ctx, suid); err != nil {
			return nil, nil, err
		}
		user, err := opuser.FindUser(ctx, suid)
		if err != nil {
			return nil, nil, err
		}
		auth, err := opuser.GetUserAuthByServerId(ctx, suid)
		if err != nil {
			return nil, nil, err
		}
		row = &umodel.PvpSeason{
			BattleMember: umodel.BattleMember{
				ID:           season.Id + "/" + suid,
				SUID:         suid,
				PublicID:     auth.PublicUserId,
				Name:         user.Name,
				Emblem:       user.EmblemId,
				ManagerLevel: user.ManagerLevel,
				Division:     user.DivisionId,
				Season:       season.Id,
				EndsAt:       season.AggregateEndTime,
				ExpiresAt:    time.UnixMilli(season.AggregateEndTime + 28*competition.DayMillis),
			},
			DeckNumber: 1,
			Day:        competition.Day(now),
		}
		deck, err := viber.LoadLiveFormation(ctx, suid, 1)
		if err == nil && len(deck.Positions) == 5 {
			row.Cards, err = viber.BattleFormationCards(ctx, suid, deck)
			row.DeckName = deck.Name
			if err == nil {
				row.Positions = deck.Positions
			}
		}
		if err != nil && !errors.Is(err, mongo.ErrNoDocuments) && status.Code(err) != codes.FailedPrecondition && status.Code(err) != codes.InvalidArgument {
			return nil, nil, err
		}
		if err = opuser.SavePvpSeason(ctx, row); err != nil {
			return nil, nil, err
		}
	} else if err != nil {
		return nil, nil, err
	}
	if row.Point < 0 {
		return nil, nil, viber.FailedPreconditionf("negative PvP rating")
	}
	if row.Day != competition.Day(now) {
		row.Day = competition.Day(now)
		row.Used = 0
		row.Tickets = 0
	}
	return row, battle, nil
}

// Training opponents are ephemeral entries. Their reserved IDs cannot collide
// with eight-character public account IDs or enter competitive standings.
type opponent struct {
	info   *papi.PvpOpponentInfo
	player *umodel.PvpSeason
}

func trainingOpponents() ([]opponent, error) {
	teams := []struct {
		id, quest, name string
		point           int64
	}{
		{"solis-pvp-npc-01", "qt-main-1-007-04", "練習ユニット A", 25},
		{"solis-pvp-npc-02", "qt-main-1-015-06", "練習ユニット B", 50},
		{"solis-pvp-npc-03", "qt-main-1-025-07", "練習ユニット C", 75},
	}
	result := make([]opponent, 0, len(teams))
	for _, team := range teams {
		roster, err := live.NPCRoster(team.quest)
		if err != nil {
			return nil, err
		}
		result = append(result, opponent{info: &papi.PvpOpponentInfo{OpponentId: team.id, Name: team.name, ManagerLevel: roster.ManagerLevel, Point: team.point, CardInfos: roster.CardInfos}})
	}
	return result, nil
}
func opponents(ctx context.Context, self *umodel.PvpSeason) ([]*papi.PvpOpponentInfo, error) {
	offered, err := opponentChoices(ctx, self)
	if err != nil {
		return nil, err
	}
	infos := make([]*papi.PvpOpponentInfo, 0, len(offered))
	for _, o := range offered {
		infos = append(infos, o.info)
	}
	return infos, nil
}
func opponentChoices(ctx context.Context, self *umodel.PvpSeason) ([]opponent, error) {
	rows, err := opuser.ListPvpOpponents(ctx, self)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return trainingOpponents()
	}
	ids := make([]string, 0, len(rows))
	for _, r := range rows {
		ids = append(ids, r.SUID)
	}
	identities, err := opuser.BattleIdentities(ctx, ids)
	if err != nil {
		return nil, err
	}
	// A zero-rated caller may follow thousands of other zero rows. Anchor
	// the positive window in the actual standings instead of the caller's rank.
	first, err := opuser.PvpRank(ctx, rows[0])
	if err != nil {
		return nil, err
	}
	last, err := opuser.PvpRank(ctx, rows[len(rows)-1])
	if err != nil {
		return nil, err
	}
	above := func(r *umodel.PvpSeason) bool {
		return r.Point > self.Point || (r.Point == self.Point && r.SUID < self.SUID)
	}
	spansSelf := above(rows[0]) && !above(rows[len(rows)-1])
	span := int32(len(rows))
	if spansSelf {
		span++
	}
	result := make([]opponent, 0, len(rows))
	for i, r := range rows {
		who, ok := identities[r.SUID]
		if !ok || len(r.Cards) != 5 {
			continue
		}
		rank := first + int32(i)
		if spansSelf && !above(r) {
			rank++
		}
		// Incomplete historical defenses can leave gaps in an otherwise contiguous page.
		if last-first+1 != span {
			rank, err = opuser.PvpRank(ctx, r)
			if err != nil {
				return nil, err
			}
		}
		result = append(result, opponent{player: r, info: &papi.PvpOpponentInfo{OpponentId: r.PublicID, Name: who.Name, ManagerLevel: who.ManagerLevel, Point: r.Point, Rank: rank, CardInfos: r.Cards}})
	}
	if len(result) == 0 {
		return trainingOpponents()
	}
	return result, nil
}

type battleMatch struct {
	self       *umodel.PvpSeason
	battle     *smodel.PvpBattle
	rival      opponent
	own, other *viber.LiveFormation
}

func match(ctx context.Context, seasonID, opponentID string, number int32, now int64) (*battleMatch, error) {
	if seasonID == "" || opponentID == "" || number <= 0 {
		return nil, viber.InvalidArgumentf("season, opponent and deck number are required")
	}
	self, battle, err := participant(ctx, viber.GetSuid(ctx).String(), seasonID, now)
	if err != nil {
		return nil, err
	}
	if now > battle.Season.EndTime {
		return nil, viber.FailedPreconditionf("season has ended")
	}
	if self.PublicID == opponentID {
		return nil, viber.InvalidArgumentf("cannot challenge yourself")
	}
	choices, err := opponentChoices(ctx, self)
	if err != nil {
		return nil, err
	}
	for _, choice := range choices {
		if choice.info.OpponentId != opponentID {
			continue
		}
		m := &battleMatch{self: self, battle: battle, rival: choice}
		m.own, err = viber.LoadLiveFormation(ctx, self.SUID, number)
		if err != nil {
			return nil, err
		}
		if r := choice.player; r != nil {
			m.other = &viber.LiveFormation{Name: r.DeckName, Positions: r.Positions}
			if len(m.other.Positions) != 5 {
				m.other, err = viber.LoadLiveFormation(ctx, r.SUID, r.DeckNumber)
			}
		}
		return m, err
	}
	return nil, viber.FailedPreconditionf("opponent list changed; refresh opponents")
}
