package test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/vertesan/solis-server/internal/db/model/solis/smodel"
	"github.com/vertesan/solis-server/internal/db/model/user/umodel"
	"github.com/vertesan/solis-server/internal/db/store/opmaster"
	"github.com/vertesan/solis-server/internal/db/store/opsolis"
	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"github.com/vertesan/solis-server/internal/db/transaction"
	"github.com/vertesan/solis-server/internal/makino/competition"
	"github.com/vertesan/solis-server/internal/makino/user"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/proto/penum"
	"github.com/vertesan/solis-server/internal/proto/ptransaction"
	"github.com/vertesan/solis-server/internal/server/rpc/servers/league"
	"google.golang.org/grpc/codes"
)

func TestPvpLeagueMultiplayerScenario(t *testing.T) {
	setupTestUser(t)
	ctx := t.Context()
	own := testConfig.TestUserSuid
	other := uuid.NewString()
	pid := strings.ToUpper(other[:8])
	if err := user.CreateUser(ctx, pid, other, "battleFixture"); err != nil {
		t.Fatal(err)
	}
	deleted := false
	t.Cleanup(func() {
		if !deleted {
			if err := user.DeleteUser(context.Background(), other); err != nil {
				t.Error(err)
			}
		}
	})
	group := "battle-test-" + other
	for _, suid := range []string{own, other} {
		u, err := opuser.FindUser(ctx, suid)
		if err != nil {
			t.Fatal(err)
		}
		u.DivisionId = group
		if err := opuser.UpsertUser(ctx, suid, u); err != nil {
			t.Fatal(err)
		}
		for _, id := range []string{"area-main-011", "area-main-015"} {
			area, err := opmaster.FindArea(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			if err := opuser.UpsertUserArea(ctx, suid, &ptransaction.UserArea{AreaId: id, ClearQuestCount: int32(len(area.QuestIds)), LastClearedTime: time.Now().UnixMilli()}); err != nil {
				t.Fatal(err)
			}
		}
	}
	pc := papi.NewPvpClient(testConfig.GrpcConn)
	lc := papi.NewLeagueClient(testConfig.GrpcConn)
	now := time.Now().UnixMilli()
	// Exercise a real, explicitly timed catalog row even on installations
	// where an administrator removed the optional permanent battle.
	id := "pvp-test-" + other
	s := &papi.PvpSeasonInfo{Id: id, Name: "test season", StartTime: now - 1, EndTime: now + 3600000, AggregateEndTime: now + 7200000, ChallengeCount: 3}
	fixture := &smodel.PvpBattle{ID: id, Season: s, Quest: competition.Catalog.PvpQuest, Rewards: competition.Catalog.PvpRewards}
	if err := opsolis.InsertPvpBattleIfAbsent(ctx, fixture); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := opsolis.DeletePvpBattle(context.Background(), id); err != nil {
			t.Error(err)
		}
	})
	l := competition.League(now)
	positions, err := opuser.FindUserDeckPositions(ctx, other, 1)
	if err != nil {
		t.Fatal(err)
	}
	var battleCards []*papi.LiveBattleCardInfo
	var leagueCards []*papi.LiveCardInfo
	for _, p := range positions {
		c, err := opuser.FindUserCard(ctx, other, p.CardId)
		if err != nil {
			t.Fatal(err)
		}
		battleCards = append(battleCards, &papi.LiveBattleCardInfo{CardId: c.CardId, Position: p.Position, Level: c.Level, Rarity: c.Rarity})
		leagueCards = append(leagueCards, &papi.LiveCardInfo{CardId: c.CardId, Position: p.Position, Level: c.Level, Rarity: c.Rarity})
	}
	expiry := time.Now().Add(28 * 24 * time.Hour)
	rival := umodel.BattleMember{ID: s.Id + "/" + other, Season: s.Id, SUID: other, PublicID: pid, Name: "battle opponent", Division: group, Point: 1, ExpiresAt: expiry}
	if err := opuser.SavePvpSeason(ctx, &umodel.PvpSeason{BattleMember: rival, DeckNumber: 1, Cards: battleCards, Day: competition.Day(now)}); err != nil {
		t.Fatal(err)
	}
	top := profileCall(t, pc.Top, &papi.Empty{})
	if top.TopResult.GetPvpSeason().GetId() != s.Id || len(top.OpponentInfos) != 1 || top.OpponentInfos[0].OpponentId != pid {
		t.Fatal("missing actual division opponent")
	}
	if now <= s.EndTime {
		assets := profileCall(t, pc.ListAsset, &papi.PvpListAssetRequest{PvpSeasonId: s.Id, OpponentId: pid, DeckNumber: 1})
		if len(assets.CharacterAssets) != 5 || len(assets.OpponentCharacterAssets) != 5 {
			t.Fatal("missing battle assets")
		}
		req := &papi.PvpStartRequest{PvpSeasonId: s.Id, OpponentId: pid, DeckNumber: 1, IsSkip: true}
		res := profileCall(t, pc.Start, req)
		if len(res.Result.GetUserInfos()) != 2 || res.Result.UserInfos[1].UserId != pid || res.Result.UserInfos[1].IsNpc || res.AddPoint <= 0 || len(res.ChallengeRewards) == 0 {
			t.Fatal("PvP did not simulate two real units and grant rewards")
		}
		rank := profileCall(t, pc.ListRanking, &papi.PvpListRankingRequest{PvpSeasonId: s.Id})
		if rank.SelfPoint != res.Point || len(rank.RankingInfos) != 2 || rank.SelfRank != 1 {
			t.Fatal("PvP standings did not settle")
		}
		record, err := opuser.FindPvpSeason(ctx, s.Id, own)
		if err != nil {
			t.Fatal(err)
		}
		record.Used = 3
		if err := opuser.SavePvpSeason(ctx, record); err != nil {
			t.Fatal(err)
		}
		profileReject(t, codes.FailedPrecondition, pc.Start, req)
	}
	ownDeck, err := opuser.FindUserDeckPositions(ctx, own, 1)
	if err != nil {
		t.Fatal(err)
	}
	for _, typ := range []penum.LeagueDeckType{1, 2} {
		got := profileCall(t, lc.SaveDeck, &papi.LeagueSaveDeckRequest{SeasonId: l.Id, DeckType: typ, DeckPositions: ownDeck})
		if len(got.DeckPositions) != 5 {
			t.Fatal("league deck did not persist")
		}
	}
	lt := profileCall(t, lc.Top, &papi.Empty{})
	if len(lt.DeckInfos) != 2 || len(lt.DeckInfos[0].DeckPositions) != 5 {
		t.Fatal("league deck projection incomplete")
	}
	ownMember, err := opuser.FindLeagueSeason(ctx, l.Id, own)
	if err != nil {
		t.Fatal(err)
	}
	rival.Season = l.Id
	rival.ID = l.Id + "/" + other
	rival.Division = ownMember.Division
	if err := opuser.SaveLeagueSeason(ctx, &umodel.LeagueSeason{BattleMember: rival, Joined: true, Grade: 1, HighestGrade: 1, DeckA: leagueCards, DeckB: leagueCards}); err != nil {
		t.Fatal(err)
	}
	// A future ready row is outside the worker's eligible window. Verify lease
	// exclusion and crash recovery using explicit clock values.
	leaseDay := competition.Day(now) + 14*competition.DayMillis
	job := &umodel.LeagueDay{ID: opuser.LeagueDayID(l.Id, own, leaseDay), Season: l.Id, SUID: own, Date: leaseDay, Ready: true, ExpiresAt: expiry}
	if err := opuser.SaveLeagueDay(ctx, job); err != nil {
		t.Fatal(err)
	}
	for i, at := range []int64{now, now + 1, now + 3*time.Minute.Milliseconds()} {
		ok, err := opuser.ClaimLeagueDay(ctx, job.ID, at)
		if err != nil || ok != (i != 1) {
			t.Fatalf("lease attempt %d: claimed=%v err=%v", i, ok, err)
		}
	}
	// Freeze a check-in for today, then advance settlement time past 15:00 JST.
	// This exercises the same transaction as the worker without a wall-clock wait.
	date := competition.Day(now)
	for _, m := range []*umodel.BattleMember{&ownMember.BattleMember, &rival} {
		p := ownDeck
		if m.SUID == other {
			p = positions
		}
		day := &umodel.LeagueDay{
			ID:        opuser.LeagueDayID(l.Id, m.SUID, date),
			SUID:      m.SUID,
			Season:    l.Id,
			Division:  m.Division,
			Date:      date,
			PublicID:  m.PublicID,
			Name:      m.Name,
			Ready:     true,
			DeckA:     p,
			DeckB:     p,
			CardsA:    leagueCards,
			CardsB:    leagueCards,
			ExpiresAt: expiry,
		}
		if err := opuser.SaveLeagueDay(ctx, day); err != nil {
			t.Fatal(err)
		}
	}
	if err := league.SettleDay(ctx, l.Id, own, date, date+16*3600000); err != nil {
		t.Fatal(err)
	}
	if err := league.SettleDay(ctx, l.Id, own, date, date+16*3600000); err != nil {
		t.Fatal(err)
	}
	detail := profileCall(t, lc.GetDailyDetail, &papi.LeagueGetDailyDetailRequest{SeasonId: l.Id, Date: date})
	if len(detail.BattleResultInfos) != 1 || detail.WinCount+detail.LoseCount != 2 || detail.Point != int64(detail.WinCount)*100 {
		t.Fatal("daily A/B matches did not settle exactly once")
	}
	replay := &papi.LeagueGetLiveResultRequest{SeasonId: l.Id, Date: date, UserId: pid, DeckType: 1}
	result := profileCall(t, lc.GetLiveResult, replay)
	if len(result.Result.GetUserInfos()) != 2 || result.Result.UserInfos[1].UserId != pid {
		t.Fatal("invalid league replay")
	}
	if got := profileCall(t, lc.ListCardHighestScoreRanking, &papi.LeagueListCardHighestScoreRankingRequest{SeasonId: l.Id}); len(got.Rankings) == 0 {
		t.Fatal("missing league card statistics")
	}
	if err := user.DeleteUser(ctx, other); err != nil {
		t.Fatal(err)
	}
	deleted = true
	fallback := profileCall(t, pc.ListOpponent, &papi.PvpListOpponentRequest{PvpSeasonId: s.Id})
	if len(fallback.OpponentInfos) == 0 {
		t.Fatal("missing training opponent after account deletion")
	}
	for _, r := range fallback.OpponentInfos {
		if r.OpponentId == pid || !strings.HasPrefix(r.OpponentId, "solis-pvp-npc-") {
			t.Fatalf("unexpected opponent after deletion: %v", r.OpponentId)
		}
	}
	profileReject(t, codes.NotFound, lc.GetLiveResult, replay)
	detail = profileCall(t, lc.GetDailyDetail, &papi.LeagueGetDailyDetailRequest{SeasonId: l.Id, Date: date})
	if len(detail.BattleResultInfos) != 0 {
		t.Fatal("deleted league opponent exposed")
	}
}

func TestPermanentVenusBattleScenario(t *testing.T) {
	setupTestUser(t)
	ctx := t.Context()
	area, err := opmaster.FindArea(ctx, "area-main-011")
	if err != nil {
		t.Fatal(err)
	}
	if err := opuser.UpsertUserArea(ctx, testConfig.TestUserSuid, &ptransaction.UserArea{AreaId: area.Id, ClearQuestCount: int32(len(area.QuestIds)), LastClearedTime: time.Now().UnixMilli()}); err != nil {
		t.Fatal(err)
	}
	active, err := opsolis.ActivePvpBattle(ctx, time.Now().UnixMilli())
	if err != nil {
		t.Fatal(err)
	}
	client := papi.NewPvpClient(testConfig.GrpcConn)
	var peerID string
	var challenger context.Context
	if active != nil && active.ID == smodel.PermanentPvpID {
		peer, publicID, peerCtx := socialTestAccount(t)
		peerID = publicID
		challenger = peerCtx
		group := "permanent-pvp-test-" + peer
		putRankingTestUser(t, testConfig.TestUserSuid, group)
		putRankingTestUser(t, peer, group)
		if err := opuser.UpsertUserArea(ctx, peer, &ptransaction.UserArea{AreaId: area.Id, ClearQuestCount: int32(len(area.QuestIds)), LastClearedTime: time.Now().UnixMilli()}); err != nil {
			t.Fatal(err)
		}
		// Both accounts enter through the real RPC; there are no seeded opponent or score rows.
		peerTop, err := client.Top(peerCtx, &papi.Empty{})
		if err != nil || peerTop.GetTopResult().GetPvpSeason().GetId() != active.ID || peerTop.GetTopResult().GetUserPvpSeason().GetPoint() != 0 {
			t.Fatalf("peer failed to enter permanent battle: %v", err)
		}
	}
	top := profileCall(t, client.Top, &papi.Empty{})
	got := top.GetTopResult()
	if active == nil {
		if got != nil {
			t.Fatal("unconfigured server invented an active PvP battle")
		}
		return
	}
	if got.GetPvpSeason().GetId() != active.ID || got.GetPvpQuest().GetMusicId() != active.Quest.MusicId {
		t.Fatal("Top does not expose the active catalog slot")
	}
	if active.ID == smodel.PermanentPvpID {
		if !active.Permanent || got.PvpSeason.Name != "常設VENUSバトル" || got.PvpSeason.ChallengeCount != 3 || len(got.PvpRewards) == 0 || got.PvpQuest.Id != "pvp-quest-180" {
			t.Fatal("permanent battle seed has invalid metadata")
		}
		end := time.Date(2099, 12, 31, 23, 59, 59, 0, time.FixedZone("JST", 9*60*60)).UnixMilli()
		if got.PvpSeason.EndTime != end || got.PvpSeason.AggregateEndTime != end || got.PvpSeason.NextStartTime != 0 || got.GetUserPvpSeason().GetPoint() != 0 {
			t.Fatalf("unexpected permanent battle dates or opening rating: %v", got.PvpSeason)
		}
		// New participants at 0 cannot be challenged, even by sending a known
		// public ID directly. Top and ListOpponent offer the same playable NPCs.
		refreshedList := profileCall(t, client.ListOpponent, &papi.PvpListOpponentRequest{PvpSeasonId: active.ID})
		if len(top.OpponentInfos) != 3 || len(refreshedList.OpponentInfos) != len(top.OpponentInfos) {
			t.Fatal("missing bootstrap opponents")
		}
		for i, r := range top.OpponentInfos {
			if !strings.HasPrefix(r.OpponentId, "solis-pvp-npc-") || r.OpponentId != refreshedList.OpponentInfos[i].OpponentId || len(r.CardInfos) != 5 {
				t.Fatalf("invalid bootstrap preview: %v", r)
			}
		}
		profileReject(t, codes.FailedPrecondition, client.Start, &papi.PvpStartRequest{PvpSeasonId: active.ID, OpponentId: peerID, DeckNumber: 1})
		trainingID := top.OpponentInfos[0].OpponentId
		var peerPoints int64
		for _, npc := range top.OpponentInfos {
			peerPoints = playTrainingOpponent(t, challenger, client, active, npc, peerID, peerPoints)
		}
		top = profileCall(t, client.Top, &papi.Empty{})
		if len(top.OpponentInfos) != 1 || top.OpponentInfos[0].OpponentId != peerID || top.OpponentInfos[0].Point != peerPoints {
			t.Fatal("rated player did not replace the NPC list")
		}
		profileReject(t, codes.FailedPrecondition, client.Start, &papi.PvpStartRequest{PvpSeasonId: active.ID, OpponentId: trainingID, DeckNumber: 1})
		projection := profileCall(t, papi.NewQuestClient(testConfig.GrpcConn).Top, &papi.Empty{}).GetPvpInfo()
		if projection.GetLatestPvpSeason().GetId() != smodel.PermanentPvpID {
			t.Fatal("quest menu does not advertise the permanent battle")
		}
		result := profileCall(t, client.Start, &papi.PvpStartRequest{PvpSeasonId: active.ID, OpponentId: peerID, DeckNumber: 1, IsSkip: true})
		sides := result.GetResult().GetUserInfos()
		if result.GetResult().GetDetailLogId() != active.Quest.Id || len(sides) != 2 || sides[0].UserId != testConfig.TestUserPublicId || sides[1].UserId != peerID || sides[1].IsNpc || result.AddPoint <= 0 || len(result.ChallengeRewards) == 0 {
			t.Fatal("permanent match did not simulate and reward a two-player battle")
		}
		after := profileCall(t, client.Top, &papi.Empty{}).GetTopResult()
		stored, err := opuser.FindPvpSeason(ctx, active.ID, testConfig.TestUserSuid)
		if err != nil || stored.Used != 1 || stored.Point != result.Point || after.PvpSeason.Id != active.ID || after.UserPvpSeason.Point != result.Point || after.UserPvpSeason.ChallengeCount != got.UserPvpSeason.ChallengeCount-1 {
			t.Fatalf("permanent rating or daily debit did not persist: %v", err)
		}
		// A JST date change restores free challenges within the same season.
		stored.Day = competition.Day(time.Now().UnixMilli()) - competition.DayMillis
		if err := opuser.SavePvpSeason(ctx, stored); err != nil {
			t.Fatal(err)
		}
		refreshed := profileCall(t, client.Top, &papi.Empty{}).GetTopResult()
		if refreshed.PvpSeason.Id != active.ID || refreshed.UserPvpSeason.ChallengeCount != active.Season.ChallengeCount || refreshed.UserPvpSeason.Point != result.Point {
			t.Fatal("daily refresh lost the permanent season rating")
		}

	}
}

// Exercise the non-skipped path used by the battle scene, including the
// hierarchy and emblem master lookups performed by its opening animation.
func playTrainingOpponent(t *testing.T, ctx context.Context, client papi.PvpClient, battle *smodel.PvpBattle, npc *papi.PvpOpponentInfo, challengerID string, points int64) int64 {
	t.Helper()
	assets, err := client.ListAsset(ctx, &papi.PvpListAssetRequest{PvpSeasonId: battle.ID, OpponentId: npc.OpponentId, DeckNumber: 1})
	if err != nil {
		t.Fatal(err)
	}
	training, err := client.Start(ctx, &papi.PvpStartRequest{PvpSeasonId: battle.ID, OpponentId: npc.OpponentId, DeckNumber: 1, IsSkip: false})
	if err != nil {
		t.Fatal(err)
	}
	result := training.GetResult()
	sides := result.GetUserInfos()
	intro := training.GetOpponentProfile()
	profile := intro.GetProfile()
	if len(sides) != 2 || sides[0].UserId != challengerID || !sides[1].IsNpc || sides[1].UserId != npc.OpponentId || profile.GetUserId() != npc.OpponentId || len(training.ChallengeRewards) == 0 {
		t.Fatal("missing NPC live or identity/rewards")
	}
	if result.DetailLogId != battle.Quest.Id || len(result.Charts) == 0 || result.PreChart == nil {
		t.Fatal("incomplete PvP playback result")
	}
	grade, err := opmaster.FindHierarchyDetailGrade(ctx, intro.GetHierarchy().GetDetailGradeId())
	if err != nil || grade.GetId() == "" || grade.GetHierarchyGradeId() == "" || grade.GetRequiredHierarchyPoint() != 0 || intro.Hierarchy.Rank != 0 {
		t.Fatalf("NPC %s cannot render its unranked Venus grade: %v", npc.OpponentId, err)
	}
	if _, err := opmaster.FindEmblem(ctx, profile.EmblemId); err != nil || sides[1].EmblemId != profile.EmblemId {
		t.Fatalf("NPC emblem cannot be rendered: %v", err)
	}
	npcCards := sides[1].GetUserDeck().GetCards()
	if len(assets.OpponentCharacterAssets) != 5 || len(npcCards) != 5 {
		t.Fatal("NPC deck must have five appearances")
	}
	for i, c := range npcCards {
		a := assets.OpponentCharacterAssets[i]
		if c.CardId != npc.CardInfos[i].CardId || c.DisplayCharacterId != a.CharacterId || c.DisplayCostumeId != a.CostumeId || c.DisplayHairId != a.HairId {
			t.Fatalf("NPC appearance mismatch at position %d", i+1)
		}
	}
	want := competition.PvpRatingChange(points, npc.Point, result.Cleared)
	if training.AddPoint != want || training.Point != points+want {
		t.Fatalf("NPC rating %d + %d should equal %d, got %d", points, want, points+want, training.Point)
	}
	return training.Point
}

func TestLeagueCohortSettlementScenario(t *testing.T) {
	setupTestUser(t)
	ctx, suid := t.Context(), testConfig.TestUserSuid
	now := time.Now().UnixMilli()
	active := competition.League(now)
	prev := competition.League(now - 7*competition.DayMillis)
	u, err := opuser.FindUser(ctx, suid)
	if err != nil {
		t.Fatal(err)
	}
	division := "league-queue-test-" + uuid.NewString()
	u.DivisionId = division
	if err := opuser.UpsertUser(ctx, suid, u); err != nil {
		t.Fatal(err)
	}
	area, err := opmaster.FindArea(ctx, "area-main-015")
	if err != nil {
		t.Fatal(err)
	}
	if err := opuser.UpsertUserArea(ctx, suid, &ptransaction.UserArea{AreaId: area.Id, ClearQuestCount: int32(len(area.QuestIds)), LastClearedTime: now}); err != nil {
		t.Fatal(err)
	}
	expiry := time.Now().Add(24 * time.Hour)
	member := &umodel.LeagueSeason{BattleMember: umodel.BattleMember{ID: prev.Id + "/" + suid, SUID: suid, Season: prev.Id, PublicID: testConfig.TestUserPublicId, Division: division + "/1", Point: 100, EndsAt: prev.EndTime, ExpiresAt: expiry}, Wins: 1, Grade: 1, HighestGrade: 1, Joined: true}
	if err := opuser.SaveLeagueSeason(ctx, member); err != nil {
		t.Fatal(err)
	}
	day := competition.Day(prev.EndTime)
	held := &umodel.LeagueDay{ID: opuser.LeagueDayID(prev.Id, suid, day), SUID: suid, Season: prev.Id, Division: member.Division, Date: day, Ready: true, ExpiresAt: expiry}
	unrelated := *held
	unrelated.ID += "/different-group"
	unrelated.Division = "other-" + member.Division
	// A frozen row can also be restored without its enrollment. Leave it
	// diagnosable, but clear its queue eligibility; a dangling member must
	// never stop a full season from reaching final standings.
	orphan := *held
	orphan.Season = "orphan-" + prev.Id
	orphan.ID = opuser.LeagueDayID(orphan.Season, suid, day)
	if err := opuser.SaveLeagueDay(ctx, &orphan); err != nil {
		t.Fatal(err)
	}
	if err := league.SettleDay(ctx, orphan.Season, suid, day, now); err != nil {
		t.Fatal(err)
	}
	recovered, err := opuser.FindLeagueDay(ctx, orphan.Season, suid, day)
	if err != nil || recovered.Ready || !recovered.Settled || !recovered.InvalidLineup {
		t.Fatalf("orphan job remained in the settlement queue: %v", err)
	}
	// Hold both jobs without racing the actual worker. The second group's row
	// deliberately remains pending throughout the successful collection below.
	err = transaction.WithTransaction(ctx, func(ctx context.Context) (any, error) {
		for _, job := range []*umodel.LeagueDay{held, &unrelated} {
			if err := opuser.SaveLeagueDay(ctx, job); err != nil {
				return nil, err
			}
			if err := opuser.DeferLeagueDay(ctx, job.ID, now+4*60*60*1000); err != nil {
				return nil, err
			}
		}
		return nil, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	client := papi.NewLeagueClient(testConfig.GrpcConn)
	home := papi.NewHomeClient(testConfig.GrpcConn)
	if got := profileCall(t, home.Enter, &papi.HomeEnterRequest{}); got.LeagueRewardResultInfo != nil {
		t.Fatal("paid league season with incomplete standings")
	}
	if got := profileCall(t, client.GetLastSeasonResult, &papi.Empty{}); got.SeasonResultInfo != nil {
		t.Fatal("reported a provisional league grade as final")
	}
	positions, err := opuser.FindUserDeckPositions(ctx, suid, 1)
	if err != nil {
		t.Fatal(err)
	}
	for _, deck := range []penum.LeagueDeckType{1, 2} {
		profileCall(t, client.SaveDeck, &papi.LeagueSaveDeckRequest{SeasonId: active.Id, DeckType: deck, DeckPositions: positions})
	}
	top := profileCall(t, client.Top, &papi.Empty{})
	if top.SeasonResultInfo != nil || len(top.DeckInfos) != 2 || len(top.DeckInfos[0].DeckPositions) != 5 {
		t.Fatal("lost pre-saved decks or assigned a provisional grade")
	}
	held.Settled = true
	if err := opuser.SaveLeagueDay(ctx, held); err != nil {
		t.Fatal(err)
	}
	top = profileCall(t, client.Top, &papi.Empty{})
	if top.SeasonResultInfo.GetLeagueGradeName() == "" || top.SeasonResultInfo.MemberAmount != 1 {
		t.Fatal("another division blocked completed cohort enrollment")
	}
	got := profileCall(t, home.Enter, &papi.HomeEnterRequest{})
	if got.LeagueRewardResultInfo.GetPoint() != 100 || len(got.LeagueRewardResultInfo.GetRewards()) != 1 || got.LeagueRewardResultInfo.Rewards[0].ResourceId != "item-league_medal" {
		t.Fatal("earned league medals were not granted after finalization")
	}
	if again := profileCall(t, home.Enter, &papi.HomeEnterRequest{}); again.LeagueRewardResultInfo != nil {
		t.Fatal("league season rewards duplicated")
	}
}
