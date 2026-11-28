package test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/vertesan/solis-server/internal/db/model/solis/smodel"
	"github.com/vertesan/solis-server/internal/db/model/solis/sname"
	"github.com/vertesan/solis-server/internal/db/model/user/umodel"
	"github.com/vertesan/solis-server/internal/db/store/opsolis"
	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"github.com/vertesan/solis-server/internal/db/transaction"
	"github.com/vertesan/solis-server/internal/makino/union"
	"github.com/vertesan/solis-server/internal/makino/user"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/proto/penum"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestGvgMultiplayerScenario(t *testing.T) {
	setupTestUser(t)
	gvg := papi.NewGvgClient(testConfig.GrpcConn)
	guild := papi.NewGuildClient(testConfig.GrpcConn)
	s := union.At(time.Now().UnixMilli())
	if !s.Active() {
		if got := profileCall(t, gvg.Top, &papi.Empty{}); got.TopResult != nil {
			t.Fatal("union battle shown during offseason")
		}
		t.Skip("union season is between matches")
	}
	ctx := t.Context()
	ids, matches, err := union.Fixtures(ctx)
	if err != nil {
		t.Fatal(err)
	}
	match, ok := union.MatchFor(matches, ids[0], s.Match)
	if !ok {
		t.Fatal("missing match")
	}
	id := uuid.New()
	suid := id.String()
	pid := strings.ToUpper(id.String()[:8])
	if err := user.CreateUser(ctx, pid, suid, "gvgIntegration"); err != nil {
		t.Fatal(err)
	}
	deleted := false
	t.Cleanup(func() {
		if !deleted {
			if err := user.DeleteUser(context.Background(), suid); err != nil {
				t.Error(err)
			}
		}
	})
	// Each guild matchup is division-local. Use an isolated fixture group so
	// real accounts cannot displace the second test user in the shortlist.
	group := "test-gvg-" + id.String()
	t.Cleanup(func() {
		err := transaction.WithTransaction(context.Background(), func(ctx context.Context) (any, error) {
			_, err := mongo.SessionFromContext(ctx).Client().Database("solis").Collection(sname.GvgMatch).DeleteMany(ctx, bson.M{"_id": bson.M{"$in": union.MatchKeys(union.MatchKey(s.Number, group, match))}})
			return nil, err
		})
		if err != nil {
			t.Error(err)
		}
	})
	own, err := opuser.FindUser(ctx, testConfig.TestUserSuid)
	if err != nil {
		t.Fatal(err)
	}
	own.DivisionId = group
	if err = opuser.UpsertUser(ctx, testConfig.TestUserSuid, own); err != nil {
		t.Fatal(err)
	}
	other, err := opuser.FindUser(ctx, suid)
	if err != nil {
		t.Fatal(err)
	}
	other.GuildId = match.Opponent(ids[0])
	other.DivisionId = group
	if err = opuser.UpsertUser(ctx, suid, other); err != nil {
		t.Fatal(err)
	}
	profileCall(t, guild.Join, &papi.GuildJoinRequest{GuildId: ids[0]})
	top := profileCall(t, gvg.Top, &papi.Empty{}).TopResult
	if top.GetCurrentMatch().GetOpponentGuildId() != other.GuildId || top.GetUserGvgSeason().GetHasChallenged() {
		t.Fatal("incorrect union fixture")
	}
	season := s.ID()
	list := profileCall(t, gvg.ListOpponent, &papi.GvgListOpponentRequest{GvgSeasonId: season})
	if len(list.OpponentInfos) != 1 || list.OpponentInfos[0].OpponentId != pid || len(list.OpponentInfos[0].CardInfos) != 5 {
		t.Fatalf("missing eligible opponent: %v", list.OpponentInfos)
	}
	assets := profileCall(t, gvg.ListAsset, &papi.GvgListAssetRequest{GvgSeasonId: season, MatchNumber: s.Match, OpponentId: pid, DeckNumber: 1})
	if len(assets.CharacterAssets) != 5 || len(assets.OpponentCharacterAssets) != 5 {
		t.Fatal("missing duel assets")
	}
	r := &papi.GvgStartRequest{GvgSeasonId: season, MatchNumber: s.Match, OpponentId: pid, DeckNumber: 1, IsSkip: true, ChallengeConsumptionType: penum.GvgChallengeConsumptionType_GvgChallengeConsumptionType_Free}
	type outcome struct {
		r   *papi.GvgStartResponse
		err error
	}
	out := make(chan outcome, 2)
	grpcCtx, cancel, err := getFullGrpcCtx()
	if err != nil {
		t.Fatal(err)
	}
	defer cancel()
	for range 2 {
		go func() { b, err := gvg.Start(grpcCtx, r); out <- outcome{b, err} }()
	}
	var battle *papi.GvgStartResponse
	failures := 0
	for range 2 {
		o := <-out
		switch status.Code(o.err) {
		case codes.OK:
			battle = o.r
		case codes.FailedPrecondition:
			failures++
		default:
			t.Fatalf("free challenge failed: %v", o.err)
		}
	}
	if battle == nil || failures != 1 {
		t.Fatal("concurrent free challenges settled more than once")
	}
	if len(battle.GetResult().GetUserInfos()) != 2 || battle.Result.UserInfos[1].IsNpc || battle.Result.UserInfos[1].UserId != pid || len(battle.ChallengeRewards) == 0 || battle.AddPoint != battle.Point || battle.Rank != 1 {
		t.Fatal("incorrect two-player union match settlement")
	}
	profileReject(t, codes.FailedPrecondition, gvg.Start, r)
	ranks := profileCall(t, gvg.ListRanking, &papi.GvgListRankingRequest{GvgSeasonId: season})
	if len(ranks.RankingInfos) != 1 || ranks.SelfPoint != battle.Point || ranks.SelfRank != 1 {
		t.Fatal("union ranking lost score")
	}
	if err := user.DeleteUser(ctx, suid); err != nil {
		t.Fatal(err)
	}
	deleted = true
	if len(profileCall(t, gvg.ListOpponent, &papi.GvgListOpponentRequest{GvgSeasonId: season}).OpponentInfos) != 0 {
		t.Fatal("deleted opponent is still listed")
	}
	profileReject(t, codes.NotFound, gvg.ListAsset, &papi.GvgListAssetRequest{GvgSeasonId: season, MatchNumber: s.Match, OpponentId: pid, DeckNumber: 1})
	if err := user.DeleteUser(ctx, testConfig.TestUserSuid); err != nil {
		t.Fatal(err)
	}
	parts, err := opsolis.FindGvgMatches(ctx, union.MatchKeys(union.MatchKey(s.Number, group, match)))
	if err != nil {
		t.Fatal(err)
	}
	var retained int64
	for _, part := range parts {
		retained += part.ScoreA + part.ScoreB
		if part.MvpSuidA == testConfig.TestUserSuid || part.MvpSuidB == testConfig.TestUserSuid {
			t.Fatal("deleted account retained union MVP ownership")
		}
	}
	if retained != battle.AddGuildPoint {
		t.Fatalf("deletion changed union score from %d to %d", battle.AddGuildPoint, retained)
	}

}

func TestGvgSeasonSettlementScenario(t *testing.T) {
	setupTestUser(t)
	ctx, suid := t.Context(), testConfig.TestUserSuid
	season := union.FromNumber(union.At(time.Now().UnixMilli()).Number - 1)
	division := "test-closed-" + uuid.NewString()
	ids, matches, err := union.Fixtures(ctx)
	if err != nil {
		t.Fatal(err)
	}
	match, ok := union.MatchFor(matches, ids[0], 1)
	if !ok {
		t.Fatal("missing prior fixture")
	}
	key := union.MatchKey(season.Number, division, match)
	doc := &smodel.GvgMatch{ID: key}
	if match.A == ids[0] {
		doc.ScoreA = 100
	} else {
		doc.ScoreB = 100
	}
	if err := opsolis.SaveGvgMatch(ctx, doc); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		err := transaction.WithTransaction(context.Background(), func(ctx context.Context) (any, error) {
			return mongo.SessionFromContext(ctx).Client().Database("solis").Collection(sname.GvgMatch).DeleteOne(ctx, bson.M{"_id": key})
		})
		if err != nil {
			t.Error(err)
		}
	})
	row := &umodel.UserGvgSeason{SUID: suid, Season: season.Number, GuildID: ids[0], DivisionID: division, TotalPoint: 100, Points: [7]int64{100}, Ranked: true, Ranking: &papi.LiveRankingInfo{UserId: testConfig.TestUserPublicId, Name: "manager"}}
	if err := opuser.SaveGvgSeason(ctx, row); err != nil {
		t.Fatal(err)
	}
	home := papi.NewHomeClient(testConfig.GrpcConn)
	result := profileCall(t, home.Enter, &papi.HomeEnterRequest{}).GetGvgRewardResultInfo()
	if result == nil || result.Rank != 1 || result.GuildRank != 1 || result.Point != 100 || len(result.RankingRewards) == 0 || len(result.GuildRankingRewards) == 0 || result.GetHierarchyChangeInfo().GetAddHierarchyPoint() != 123 {
		t.Fatalf("incorrect season reward result: %v", result)
	}
	if repeated := profileCall(t, home.Enter, &papi.HomeEnterRequest{}).GetGvgRewardResultInfo(); repeated != nil {
		t.Fatal("duplicate closed season payout")
	}
	state, err := opuser.FindGvgSeason(ctx, suid, season.Number)
	if err != nil || !state.Settled {
		t.Fatalf("settlement not persisted: %v", err)
	}
}
