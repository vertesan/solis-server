package pvp

import (
	"context"
	"errors"
	"slices"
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
	if row.Day != competition.Day(now) {
		row.Day = competition.Day(now)
		row.Used = 0
		row.Tickets = 0
	}
	return row, battle, nil
}

func opponents(ctx context.Context, self *umodel.PvpSeason) ([]*papi.PvpOpponentInfo, error) {
	rows, err := opuser.ListPvpOpponents(ctx, self)
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.SUID)
	}
	identities, err := opuser.BattleIdentities(ctx, ids)
	if err != nil {
		return nil, err
	}
	rank, err := opuser.PvpRank(ctx, self)
	if err != nil {
		return nil, err
	}
	higher := int32(0)
	for _, r := range rows {
		if r.Point > self.Point || (r.Point == self.Point && r.SUID < self.SUID) {
			higher++
		}
	}
	result := make([]*papi.PvpOpponentInfo, 0, len(rows))
	for i, r := range rows {
		pos := rank - higher + int32(i)
		if int32(i) >= higher {
			pos++
		}
		current, exists := identities[r.SUID]
		if !exists || len(r.Cards) != 5 {
			continue
		}
		result = append(result, &papi.PvpOpponentInfo{OpponentId: r.PublicID, Name: current.Name, ManagerLevel: current.ManagerLevel, Point: r.Point, Rank: pos, CardInfos: r.Cards})
	}
	return result, nil
}

func match(ctx context.Context, seasonID, publicID string, number int32, now int64) (*umodel.PvpSeason, *umodel.PvpSeason, *viber.LiveFormation, *viber.LiveFormation, *smodel.PvpBattle, error) {
	if seasonID == "" || publicID == "" || number <= 0 {
		return nil, nil, nil, nil, nil, viber.InvalidArgumentf("season, opponent and deck number are required")
	}
	self, battle, err := participant(ctx, viber.GetSuid(ctx).String(), seasonID, now)
	if err != nil {
		return nil, nil, nil, nil, nil, err
	}
	if now > battle.Season.EndTime {
		return nil, nil, nil, nil, nil, viber.FailedPreconditionf("season has ended")
	}
	auth, err := opuser.GetUserAuthByPublicId(ctx, publicID)
	if err != nil {
		return nil, nil, nil, nil, nil, err
	}
	if self.SUID == auth.ServerUserId {
		return nil, nil, nil, nil, nil, viber.InvalidArgumentf("cannot challenge yourself")
	}
	rival, err := opuser.FindPvpSeason(ctx, seasonID, auth.ServerUserId)
	if err != nil {
		return nil, nil, nil, nil, nil, err
	}
	if rival.Division != self.Division {
		return nil, nil, nil, nil, nil, status.Error(codes.NotFound, "opponent not in division")
	}
	offered, err := opuser.ListPvpOpponents(ctx, self)
	if err != nil {
		return nil, nil, nil, nil, nil, err
	}
	if !slices.ContainsFunc(offered, func(row *umodel.PvpSeason) bool { return row.SUID == rival.SUID && len(row.Cards) == 5 }) {
		return nil, nil, nil, nil, nil, viber.FailedPreconditionf("opponent list changed; refresh opponents")
	}
	own, err := viber.LoadLiveFormation(ctx, self.SUID, number)
	if err != nil {
		return nil, nil, nil, nil, nil, err
	}
	other := &viber.LiveFormation{Name: rival.DeckName, Positions: rival.Positions}
	if len(other.Positions) != 5 {
		other, err = viber.LoadLiveFormation(ctx, rival.SUID, rival.DeckNumber)
	}
	return self, rival, own, other, battle, err
}
