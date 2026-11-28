package test

import (
	"context"
	"github.com/google/uuid"
	"github.com/vertesan/solis-server/internal/db/model/solis/sname"
	"github.com/vertesan/solis-server/internal/db/model/user/umodel"
	"github.com/vertesan/solis-server/internal/db/store/opmaster"
	"github.com/vertesan/solis-server/internal/db/store/opsolis"
	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"github.com/vertesan/solis-server/internal/db/transaction"
	userlogic "github.com/vertesan/solis-server/internal/makino/user"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/proto/penum"
	"github.com/vertesan/solis-server/internal/proto/ptransaction"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"google.golang.org/grpc/codes"
	"testing"
	"time"
)

func putRankingTestUser(t *testing.T, suid, division string) {
	t.Helper()
	ctx := t.Context()
	u, e := opuser.FindUser(ctx, suid)
	if e != nil {
		t.Fatal(e)
	}
	u.DivisionId = division
	if e = opuser.UpsertUser(ctx, suid, u); e != nil {
		t.Fatal(e)
	}
	if e = opuser.RestoreUserRankings(ctx, suid); e != nil {
		t.Fatal(e)
	}
}
func isolateRankingTest(t *testing.T) string {
	t.Helper()
	group := "rank-test-" + uuid.NewString()
	t.Cleanup(func() {
		err := transaction.WithTransaction(context.Background(), func(ctx context.Context) (any, error) {
			_, err := mongo.SessionFromContext(ctx).Client().Database("solis").Collection(opsolis.HierarchyFirstCollection).DeleteMany(ctx, bson.M{"division": group})
			return nil, err
		})
		if err != nil {
			t.Error(err)
		}
	})
	putRankingTestUser(t, testConfig.TestUserSuid, group)
	return group
}
func TestMultiplayerLeaderboards(t *testing.T) {
	setupTestUser(t)
	ctx := t.Context()
	suid := testConfig.TestUserSuid
	group := isolateRankingTest(t)
	peer, pid, peerCtx := socialTestAccount(t)
	putRankingTestUser(t, peer, group)
	areas, err := opmaster.FindAllAreas(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var contest string
	var tower []string
	var towerArea string
	for _, a := range areas {
		if a.Type == penum.AreaType_AreaType_Contest && len(a.QuestIds) > 0 {
			contest = a.QuestIds[0]
		}
		if a.Type == penum.AreaType_AreaType_Tower && len(a.QuestIds) > 2 {
			tower = a.QuestIds
			towerArea = a.Id
		}
	}
	if contest == "" || towerArea == "" {
		t.Fatal("contest and tower master fixtures required")
	}
	for i, id := range []string{suid, peer} {
		score := int64(10000 * (i + 1))
		h, e := opuser.FindUserHierarchy(ctx, id)
		if e != nil {
			t.Fatal(e)
		}
		h.CurrentFixedPoint = score
		h.CurrentVariablePoint = 0
		if e = opuser.UpsertUserHierarchy(ctx, id, h); e != nil {
			t.Fatal(e)
		}
		if e := opuser.UpsertUserCompany(ctx, id, &ptransaction.UserCompany{EnjoyPoint: score, TrustPoint: int64(i + 1)}); e != nil {
			t.Fatal(e)
		}
		c, e := opuser.FindUserCharacter(ctx, id, "char-ai")
		if e != nil {
			t.Fatal(e)
		}
		c.CompanyEnjoyPoint = score
		if e := opuser.UpsertUserCharacter(ctx, id, c); e != nil {
			t.Fatal(e)
		}
		if e := opuser.UpsertUserFanEventRanking(ctx, &umodel.UserFanEventRanking{SUID: id, ActivityFanEventId: "act-fan-01", BestScore: score, CharacterIds: []string{"char-ai"}}); e != nil {
			t.Fatal(e)
		}
		if e := opuser.UnlockUserQuestsForGod(ctx, id, []*ptransaction.UserQuest{{QuestId: contest, HighestScore: score, LastClearedTime: time.Now().UnixMilli()}, {QuestId: tower[i], LastClearedTime: time.Now().UnixMilli()}}); e != nil {
			t.Fatal(e)
		}
	}
	result := &papi.LiveResult{Cleared: true, UserInfos: []*papi.LiveUserInfo{{Index: 1, UserId: pid, UserDeck: &papi.LiveUserDeck{DeckName: "peer unit"}, UserResult: &papi.LiveUserResult{Score: 20000}}}, Charts: []*papi.LiveChart{{Number: 1, Beats: []*papi.LiveBeat{{CardIndex: 1, Score: 20000}}}}}
	if err := opuser.SaveQuestLiveResult(ctx, peer, contest, result, true); err != nil {
		t.Fatal(err)
	}
	hc := papi.NewHierarchyClient(testConfig.GrpcConn)
	qc := papi.NewQuestClient(testConfig.GrpcConn)
	cc := papi.NewCompanyClient(testConfig.GrpcConn)
	if _, err := hc.Top(peerCtx, &papi.Empty{}); err != nil {
		t.Fatal(err)
	}
	top := profileCall(t, hc.Top, &papi.Empty{})
	if top.UserHierarchyInfo.CurrentRank != 2 {
		t.Fatalf("incorrect Venus rank %v", top.UserHierarchyInfo)
	}
	foundFirst := false
	for _, reward := range top.DivisionRewardInfos {
		if reward.GetCanReceive() && reward.GetFirstUserInfo().GetUserId() == pid {
			foundFirst = true
		}
	}
	if !foundFirst {
		t.Fatal("peer did not unlock division achievement for the caller")
	}
	h := profileCall(t, hc.ListRanking, &papi.Empty{})
	if len(h.RankUserInfos) != 2 || h.RankUserInfos[0].UserId != pid || h.RankUserInfos[1].CurrentRank != 2 {
		t.Fatalf("unexpected Venus ranks: %v", h.RankUserInfos)
	}
	c := profileCall(t, cc.ListRanking, &papi.Empty{})
	if c.SelfRank != 2 || len(c.RankingInfos) != 2 || c.RankingInfos[0].UserId != pid || c.RankingInfos[0].CurrentPoint != 20002 {
		t.Fatalf("incorrect company rows %v", c.RankingInfos)
	}
	char := profileCall(t, cc.ListEnjoyCharacterRanking, &papi.CompanyListEnjoyCharacterRankingRequest{CharacterId: "char-ai"})
	if char.SelfRank != 2 || len(char.RankingInfos) != 2 || char.RankingInfos[0].UserId != pid {
		t.Fatal("incorrect character leaderboard")
	}
	fan := profileCall(t, papi.NewActivityClient(testConfig.GrpcConn).GetFanEventRanking, &papi.ActivityGetFanEventRankingRequest{ActivityFanEventId: "act-fan-01"})
	if fan.SelfRank != 2 || len(fan.RankInfos) != 2 || fan.RankInfos[0].UserId != pid {
		t.Fatal("incorrect fan-event leaderboard")
	}
	q := profileCall(t, qc.ListContestRanking, &papi.QuestListContestRankingRequest{QuestId: contest})
	if q.SelfHighestRank != 2 || len(q.Ranks) != 2 || q.Ranks[0].UserId != pid || !q.Ranks[0].IsLiveResultDetailAvailable {
		t.Fatalf("incorrect contest ranks %v", q)
	}
	towers := profileCall(t, qc.ListTowerRanking, &papi.QuestListTowerRankingRequest{AreaId: towerArea})
	if towers.SelfHighestRank != 2 || len(towers.Ranks) != 2 || towers.Ranks[0].QuestId != tower[1] {
		t.Fatal("incorrect tower floor order")
	}
	latest := profileCall(t, qc.ListLatestClear, &papi.QuestListLatestClearRequest{QuestId: contest})
	if len(latest.Clears) != 1 || latest.Clears[0].UserId != pid {
		t.Fatal("missing peer clear")
	}
	replay := &papi.QuestGetRankingLiveResultRequest{QuestId: contest, UserId: pid}
	if r := profileCall(t, qc.GetRankingLiveResult, replay); r.Result.GetUserInfos()[0].UserDeck.DeckName != "peer unit" {
		t.Fatal("wrong peer replay")
	}
	if err := userlogic.DeleteUser(context.Background(), peer); err != nil {
		t.Fatal(err)
	}
	c = profileCall(t, cc.ListRanking, &papi.Empty{})
	if c.SelfRank != 1 || len(c.RankingInfos) != 1 {
		t.Fatal("deleted manager remains ranked")
	}
	profileReject(t, codes.NotFound, qc.GetRankingLiveResult, replay)
	top = profileCall(t, hc.Top, &papi.Empty{})
	for _, reward := range top.DivisionRewardInfos {
		if reward.GetFirstUserInfo().GetUserId() == pid {
			t.Fatal("deleted achiever's profile is still public")
		}
	}
}

func TestMultiplayerDivisionMove(t *testing.T) {
	setupTestUser(t)
	ctx := t.Context()
	suid := testConfig.TestUserSuid
	backupMakinoCatalogCollections(t, sname.Division)
	original, err := opuser.FindUser(ctx, suid)
	if err != nil {
		t.Fatal(err)
	}
	target := "division-test-" + uuid.NewString()
	if err := opsolis.UpsertDivision(ctx, &papi.DivisionInfo{Id: target, LevelAvg: 300}); err != nil {
		t.Fatal(err)
	}
	if err := opuser.UpsertUserCompany(ctx, suid, &ptransaction.UserCompany{EnjoyPoint: 322}); err != nil {
		t.Fatal(err)
	}
	if err := opuser.UpsertUserFanEventRanking(ctx, &umodel.UserFanEventRanking{SUID: suid, ActivityFanEventId: "act-fan-01", BestScore: 9000}); err != nil {
		t.Fatal(err)
	}
	div := papi.NewDivisionClient(testConfig.GrpcConn)
	profileReject(t, codes.NotFound, div.Move, &papi.DivisionMoveRequest{DivisionId: "unknown-division"})
	r := profileCall(t, div.Move, &papi.DivisionMoveRequest{DivisionId: target})
	moved := r.GetCommonResponse().GetUpdatedData().GetUser()
	if moved.GetDivisionId() != target || moved.GetFirstDivisionId() != original.FirstDivisionId || moved.GetDivisionMovedTime() == 0 {
		t.Fatal("invalid group transfer")
	}
	c := profileCall(t, papi.NewCompanyClient(testConfig.GrpcConn).ListRanking, &papi.Empty{})
	if len(c.RankingInfos) != 1 || c.SelfPoint != 322 || c.SelfRank != 1 {
		t.Fatal("company ranking did not move groups")
	}
	h := papi.NewHierarchyClient(testConfig.GrpcConn)
	if got := profileCall(t, h.ListRanking, &papi.Empty{}); len(got.RankUserInfos) != 0 {
		t.Fatal("recent transfer is published during the Venus rank hold")
	}
	if got := profileCall(t, h.Top, &papi.Empty{}); got.UserHierarchyInfo.CurrentRank != 0 {
		t.Fatal("recently moved manager should be unranked")
	}
	fan := profileCall(t, papi.NewActivityClient(testConfig.GrpcConn).GetFanEventRanking, &papi.ActivityGetFanEventRankingRequest{ActivityFanEventId: "act-fan-01"})
	if fan.SelfScore != 0 || fan.SelfRank != 0 {
		t.Fatal("transferred group fan-event scores were retained")
	}
}
