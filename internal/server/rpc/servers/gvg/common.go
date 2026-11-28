package gvg

import (
	"context"
	"errors"
	"fmt"
	"github.com/google/uuid"
	"github.com/vertesan/solis-server/internal/db/model/user/umodel"
	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"github.com/vertesan/solis-server/internal/makino/union"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/proto/ptransaction"
	"github.com/vertesan/solis-server/internal/server/rpc/servers/internal/viber"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"time"
)

type GvgServer struct{ papi.UnimplementedGvgServer }
type encounter struct {
	state *umodel.UserGvgSeason

	season union.Season
	match  union.Match
	user   *ptransaction.User
}

func activeEncounter(ctx context.Context, suid, id string, number int32, now time.Time) (*encounter, error) {
	season := union.At(now.UnixMilli())
	if !season.Active() || id != season.ID() || number != season.Match {
		return nil, viber.FailedPreconditionf("union match is no longer active")
	}
	user, err := opuser.FindUser(ctx, suid)
	if err != nil {
		return nil, err
	}
	_, matches, err := union.Fixtures(ctx)
	if err != nil {
		return nil, err
	}
	match, ok := union.MatchFor(matches, user.GuildId, season.Match)
	if !ok {
		return nil, viber.FailedPreconditionf("join a union before challenging")
	}
	state, err := playerSeason(ctx, suid, season, user)
	if err != nil {
		return nil, err
	}
	return &encounter{state: state, season: season, match: match, user: user}, nil
}

type opponent struct {
	suid      string
	formation *viber.LiveFormation
	info      *papi.GvgOpponentInfo
}

func (e *encounter) opponents(ctx context.Context) ([]opponent, error) {
	// Rotate the index seek for each completed challenge. Reopening the
	// opponent list or retrying ListAsset keeps the same three choices.
	key := fmt.Sprintf("%s:%d:%d:%d", e.state.SUID, e.season.Number, e.season.Match, e.state.Attempts[e.season.Match-1])
	pivot := uuid.NewSHA1(uuid.NameSpaceOID, []byte(key)).String()
	rows, err := opuser.NearestGuildMembers(ctx, e.user.DivisionId, e.match.Opponent(e.user.GuildId), e.user.ManagerLevel, pivot)
	if err != nil {
		return nil, err
	}
	var out []opponent
	for _, row := range rows {
		p, err := opuser.FindUserPublic(ctx, row.SUID)
		if errors.Is(err, mongo.ErrNoDocuments) {
			continue
		}
		if err != nil {
			return nil, err
		}
		s, err := opuser.FindGvgSeason(ctx, row.SUID, e.season.Number)
		if err != nil {
			return nil, err
		}
		n := int32(1)
		if s != nil && s.DeckNumber > 0 {
			n = s.DeckNumber
		}
		f, cards, err := opponentFormation(ctx, row.SUID, n)
		if err != nil {
			return nil, err
		}
		if f == nil && n != 1 {
			f, cards, err = opponentFormation(ctx, row.SUID, 1)
			if err != nil {
				return nil, err
			}
		}
		if f == nil {
			continue
		}
		out = append(out, opponent{row.SUID, f, &papi.GvgOpponentInfo{OpponentId: p.PublicUserId, Name: row.Name, ManagerLevel: row.Level, CardInfos: cards}})
		if len(out) == 3 {
			break
		}
	}
	return out, nil
}
func opponentFormation(ctx context.Context, suid string, number int32) (*viber.LiveFormation, []*papi.LiveBattleCardInfo, error) {
	f, err := viber.LoadLiveFormation(ctx, suid, number)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	cards, err := viber.BattleFormationCards(ctx, suid, f)
	if errors.Is(err, mongo.ErrNoDocuments) || status.Code(err) == codes.FailedPrecondition {
		return nil, nil, nil
	}
	return f, cards, err
}
func (e *encounter) findOpponent(ctx context.Context, id string) (*opponent, error) {
	list, err := e.opponents(ctx)
	if err != nil {
		return nil, err
	}
	for i := range list {
		if list[i].info.OpponentId == id {
			return &list[i], nil
		}
	}
	return nil, status.Error(codes.NotFound, "union opponent no longer available")
}
func playerSeason(ctx context.Context, suid string, s union.Season, user *ptransaction.User) (*umodel.UserGvgSeason, error) {
	row, err := opuser.FindGvgSeason(ctx, suid, s.Number)
	if err != nil {
		return nil, err
	}
	if row != nil && (row.DivisionID != user.DivisionId || row.GuildID != user.GuildId) {
		return nil, viber.FailedPreconditionf("union membership changed during the season")
	}
	if row == nil {
		row = &umodel.UserGvgSeason{SUID: suid, Season: s.Number, GuildID: user.GuildId, DivisionID: user.DivisionId}
	}
	return row, nil
}
