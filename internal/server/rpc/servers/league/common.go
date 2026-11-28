package league

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/vertesan/solis-server/internal/db/model/user/umodel"
	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"github.com/vertesan/solis-server/internal/db/transaction"
	"github.com/vertesan/solis-server/internal/makino/competition"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/proto/penum"
	"github.com/vertesan/solis-server/internal/proto/ptransaction"
	"github.com/vertesan/solis-server/internal/server/rpc/servers/internal/viber"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

const hour = int64(time.Hour / time.Millisecond)

var errLeagueAggregating = status.Error(codes.FailedPrecondition, "previous league standings are still being calculated")

func seasonMember(ctx context.Context, suid string, season *papi.LeagueSeasonInfo) (*umodel.LeagueSeason, error) {
	r, err := opuser.FindLeagueSeason(ctx, season.Id, suid)
	if err == nil {
		return r, nil
	}
	if !errors.Is(err, mongo.ErrNoDocuments) {
		return nil, err
	}
	if err := opuser.LockSocialAccounts(ctx, suid); err != nil {
		return nil, err
	}
	u, err := opuser.FindUser(ctx, suid)
	if err != nil {
		return nil, err
	}
	a, err := opuser.GetUserAuthByServerId(ctx, suid)
	if err != nil {
		return nil, err
	}
	grade, highest := int32(1), int32(1)
	prev, err := opuser.FindLeagueSeason(ctx, season.PreId, suid)
	if err == nil && prev.Joined {
		result, err := viber.FinalLeagueResult(ctx, prev, time.Now().UnixMilli())
		if err != nil {
			return nil, err
		}
		if result == nil {
			return nil, errLeagueAggregating
		}
		grade = prev.Grade
		switch result.SeasonResultType {
		case penum.LeagueSeasonResultType_LeagueSeasonResultType_Upgrade:
			grade++
		case penum.LeagueSeasonResultType_LeagueSeasonResultType_Downgrade:
			grade--
		}
		highest = max(prev.HighestGrade, grade)
	} else if err != nil && !errors.Is(err, mongo.ErrNoDocuments) {
		return nil, err
	}
	r = &umodel.LeagueSeason{
		BattleMember: umodel.BattleMember{
			ID:           season.Id + "/" + suid,
			SUID:         suid,
			Season:       season.Id,
			PublicID:     a.PublicUserId,
			Name:         u.Name,
			Emblem:       u.EmblemId,
			ManagerLevel: u.ManagerLevel,
			Division:     fmt.Sprintf("%s/%d", u.DivisionId, grade),
			EndsAt:       season.EndTime,
			ExpiresAt:    time.UnixMilli(season.EndTime + 28*competition.DayMillis),
		},
		Grade:        grade,
		HighestGrade: highest,
	}
	decks, err := opuser.LeaguePositions(ctx, suid, season.Id)
	if err != nil {
		return nil, err
	}
	if err := summarizeLeagueDecks(ctx, r, decks); err != nil {
		return nil, err
	}
	return opuser.EnrollLeague(ctx, r)
}

// Rebuild both deck summaries from a bounded ownership query. Pre-saved
// lineups survive a delayed grade assignment at the weekly boundary.

func summarizeLeagueDecks(ctx context.Context, m *umodel.LeagueSeason, decks [2][]*ptransaction.UserDeckPosition) error {
	var ids []string
	for _, d := range decks {
		for _, p := range d {
			ids = append(ids, p.GetCardId())
		}
	}
	if len(ids) == 0 {
		m.DeckA = nil
		m.DeckB = nil
		return nil
	}
	owned, err := opuser.FindBattleCards(ctx, m.SUID, ids)
	if err != nil {
		return err
	}
	byID := map[string]*ptransaction.UserCard{}
	for _, card := range owned {
		byID[card.CardId] = card
	}
	var summaries [2][]*papi.LiveCardInfo
	for i, positions := range decks {
		for _, pos := range positions {
			if card := byID[pos.CardId]; card != nil {
				summaries[i] = append(summaries[i], &papi.LiveCardInfo{CardId: card.CardId, Position: pos.Position, Level: card.Level, Rarity: card.Rarity, EvolutionLevel: card.EvolutionLevel})
			}
		}
	}
	m.DeckA, m.DeckB = summaries[0], summaries[1]
	m.Joined = m.Joined || len(m.DeckA) == 5 && len(m.DeckB) == 5
	return nil
}

func checkin(ctx context.Context, member *umodel.LeagueSeason, now int64, decks [2][]*ptransaction.UserDeckPosition) error {
	date := competition.CheckinDate(now)
	if (now >= competition.Day(now)+12*hour && now < competition.Day(now)+15*hour) || competition.League(date).Id != member.Season {
		return nil
	}
	day, err := opuser.FindLeagueDay(ctx, member.Season, member.SUID, date)
	if err != nil && !errors.Is(err, mongo.ErrNoDocuments) {
		return err
	}
	if day == nil {
		day = &umodel.LeagueDay{
			ID:        opuser.LeagueDayID(member.Season, member.SUID, date),
			Date:      date,
			SUID:      member.SUID,
			Name:      member.Name,
			PublicID:  member.PublicID,
			Division:  member.Division,
			Season:    member.Season,
			ExpiresAt: member.ExpiresAt,
		}
	}
	samePosition := func(a, b *ptransaction.UserDeckPosition) bool { return proto.Equal(a, b) }
	sameCard := func(a, b *papi.LiveCardInfo) bool { return proto.Equal(a, b) }
	if day.Point == member.Point && day.Ready == (len(decks[0]) == 5 && len(decks[1]) == 5) && slices.EqualFunc(decks[0], day.DeckA, samePosition) && slices.EqualFunc(decks[1], day.DeckB, samePosition) && slices.EqualFunc(day.CardsA, member.DeckA, sameCard) && slices.EqualFunc(day.CardsB, member.DeckB, sameCard) {
		return nil
	}
	day.DeckA, day.DeckB = decks[0], decks[1]
	day.CardsA, day.CardsB = member.DeckA, member.DeckB
	day.Point = member.Point
	day.Ready = len(decks[0]) == 5 && len(decks[1]) == 5
	return opuser.SaveLeagueDay(ctx, day)
}

func cardResults(ctx context.Context, r *umodel.LeagueSeason) ([]*papi.LeagueSeasonCardResultInfo, error) {
	rows, err := opuser.ListOwnLeagueCards(ctx, r.Season, r.SUID)
	if err != nil {
		return nil, err
	}
	var out []*papi.LeagueSeasonCardResultInfo
	for _, v := range rows {
		out = append(out, &papi.LeagueSeasonCardResultInfo{CardInfo: v.Card, HighestScore: v.Highest, SkillActivationRatePermil: v.Rate, MvpCount: v.MVP, JoinCount: v.Joins})
	}
	return out, nil
}

func requested(ctx context.Context, id string) (*umodel.LeagueSeason, error) {
	s := competition.League(time.Now().UnixMilli())
	if id != s.Id && id != s.PreId {
		return nil, status.Error(codes.NotFound, "unknown league season")
	}
	suid := viber.GetSuid(ctx).String()
	if err := viber.RequireFunctionUnlocked(ctx, suid, penum.FunctionLockType_FunctionLockType_League); err != nil {
		return nil, err
	}
	if id == s.Id {
		var row *umodel.LeagueSeason
		err := transaction.WithTransaction(ctx, func(ctx context.Context) (any, error) {
			var err error
			row, err = seasonMember(ctx, suid, s)
			return nil, err
		})
		return row, err
	}
	return opuser.FindLeagueSeason(ctx, id, suid)
}

func cardRanks(ctx context.Context, id, field string) ([]*papi.LeagueCardRanking, error) {
	r, err := requested(ctx, id)
	if err != nil {
		return nil, err
	}
	rows, err := opuser.ListLeagueCardRanks(ctx, id, r.Division, field)
	if err != nil {
		return nil, err
	}
	var result []*papi.LeagueCardRanking
	ids := make([]string, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.SUID)
	}
	identities, err := opuser.BattleIdentities(ctx, ids)
	if err != nil {
		return nil, err
	}
	for i, row := range rows {
		current, ok := identities[row.SUID]
		if !ok {
			continue
		}
		value := row.Highest
		if field == "rate" {
			value = int64(row.Rate)
		} else if field == "mvp" {
			value = int64(row.MVP)
		}
		result = append(result, &papi.LeagueCardRanking{UserId: row.PublicID, Name: current.Name, EmblemId: current.Emblem, Rank: int32(i + 1), Value: value, CardInfo: row.Card})
	}
	return result, nil
}
