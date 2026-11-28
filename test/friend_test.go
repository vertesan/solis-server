package test

import (
	"context"
	"errors"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"github.com/vertesan/solis-server/internal/makino/user"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/proto/penum"
	"github.com/vertesan/solis-server/internal/proto/ptransaction"
	"github.com/vertesan/solis-server/internal/utils/jwto"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"google.golang.org/grpc/metadata"
	"google.golang.org/protobuf/proto"
	"slices"
	"strings"
	"testing"
	"time"
)

func socialTestAccount(t *testing.T) (string, string, context.Context) {
	t.Helper()
	sid := uuid.NewString()
	pid := strings.ToUpper(sid[:8])
	if err := user.CreateUser(t.Context(), pid, sid, "socialTest1"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := opuser.FindUserPublic(context.Background(), sid); errors.Is(err, mongo.ErrNoDocuments) {
			return
		}
		if err := user.DeleteUser(context.Background(), sid); err != nil {
			t.Error(err)
		}
	})
	ctx, cancel, err := getFullGrpcCtx()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cancel)
	token, err := jwto.CreateGameAuthToken(jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{"sub": sid, "iat": time.Now().Unix(), "exp": time.Now().Add(time.Hour).Unix(), "itn": uuid.NewString()}))
	if err != nil {
		t.Fatal(err)
	}
	md, _ := metadata.FromOutgoingContext(ctx)
	md = md.Copy()
	md.Set("x-auth-token", token)
	return sid, pid, metadata.NewOutgoingContext(context.WithoutCancel(ctx), md)
}

func TestFriendMultiplayerScenario(t *testing.T) {
	setupTestUser(t)
	ctx := t.Context()
	sid, pid, other := socialTestAccount(t)
	other, cancel := context.WithTimeout(other, 30*time.Second)
	defer cancel()
	friends := papi.NewFriendClient(testConfig.GrpcConn)
	profile := papi.NewProfileClient(testConfig.GrpcConn)
	if got := profileCall(t, profile.FindUser, &papi.ProfileFindUserRequest{UserId: pid}); got.UserId != sid {
		t.Fatal("name card missing peer")
	}
	req := &papi.FriendApplyRequest{UserId: pid}
	if got := profileCall(t, friends.Apply, req); !got.Applied {
		t.Fatal("unable to request friendship")
	}
	if got := profileCall(t, friends.Apply, req); !got.IsAlreadyOffering {
		t.Fatal("duplicate request")
	}
	applied, err := friends.ListApplied(other, &papi.Empty{})
	if err != nil || len(applied.GetProfiles()) != 1 {
		t.Fatalf("incoming request %v", err)
	}
	rev, err := friends.Apply(other, &papi.FriendApplyRequest{UserId: testConfig.TestUserPublicId})
	if err != nil || !rev.IsAlreadyOffered {
		t.Fatalf("crossed request: %v", err)
	}
	if _, err := friends.Reject(other, &papi.FriendRejectRequest{UserId: testConfig.TestUserPublicId}); err != nil {
		t.Fatal(err)
	}
	profileCall(t, friends.Apply, req)
	profileCall(t, friends.CancelAll, &papi.Empty{})
	if len(profileCall(t, friends.ListApplying, &papi.Empty{}).Profiles) != 0 {
		t.Fatal("cancel left outgoing request")
	}
	profileCall(t, friends.Apply, req)
	approve, err := friends.Approve(other, &papi.FriendApproveRequest{UserId: testConfig.TestUserPublicId})
	if err != nil || !approve.GetApproved() {
		t.Fatalf("approve failed: %v", err)
	}
	if got := profileCall(t, friends.List, &papi.Empty{}); len(got.Profiles) != 1 || got.Profiles[0].UserId != pid {
		t.Fatal("approved friend missing")
	}
	if got := profileCall(t, profile.Top, &papi.Empty{}); len(got.FriendProfiles) != 1 {
		t.Fatal("name card list missing friend")
	}
	profileCall(t, friends.Delete, &papi.FriendDeleteRequest{UserIds: []string{pid}})
	if got, err := friends.List(other, &papi.Empty{}); err != nil || len(got.GetProfiles()) != 0 {
		t.Fatalf("asymmetric delete: %v", err)
	}
	profileCall(t, friends.Apply, req)
	if err := user.DeleteUser(ctx, sid); err != nil {
		t.Fatal(err)
	}
	if got := profileCall(t, friends.ListApplying, &papi.Empty{}); len(got.Profiles) != 0 {
		t.Fatal("deleted account remained visible")
	}
	if e, err := opuser.FindFriendEdge(ctx, sid, testConfig.TestUserSuid); err != nil || e != nil {
		t.Fatalf("orphaned friend edge: %v", err)
	}
	if got := profileCall(t, friends.Apply, req); !got.IsAccountDeleted {
		t.Fatal("missing deleted flag")
	}
}

func TestSocialShowcaseScenario(t *testing.T) {
	setupTestUser(t)
	ctx := t.Context()
	owner, pid, _ := socialTestAccount(t)
	row, err := opuser.FindUserShowcase(ctx, owner, 1)
	if err != nil {
		t.Fatal(err)
	}
	row.IsOpen = true
	row.ThumbnailAssetId = uuid.NewString()
	row.HashTagIds = []string{"hashtag-char-skr"}
	if err := opuser.UpsertUserShowcase(ctx, owner, row); err != nil {
		t.Fatal(err)
	}
	if err := opuser.UpsertUserShowcaseLayout(ctx, owner, 1, &papi.ShowcaseLayoutInfo{}); err != nil {
		t.Fatal(err)
	}
	client := papi.NewShowcaseClient(testConfig.GrpcConn)
	get := profileCall(t, client.Get, &papi.ShowcaseGetRequest{UserId: pid})
	if len(get.ShowcaseInfos) != 1 || get.ShowcaseInfos[0].ProfileInfo.UserId != pid {
		t.Fatal("target gallery not rendered")
	}
	if got := profileCall(t, client.Display, &papi.ShowcaseDisplayRequest{UserId: pid, Number: 1}); !got.IsViewable || got.LayoutInfo == nil {
		t.Fatal("missing open case")
	}
	if got := profileCall(t, client.SearchHashtagList, &papi.ShowcaseSearchHashtagListRequest{HashtagId: "hashtag-char-skr", IsHead: true}); len(got.ShowcaseInfos) == 0 {
		t.Fatal("tagged case missing")
	}
	like := &papi.ShowcaseLikeRequest{UserId: pid, Number: 1}
	first := profileCall(t, client.Like, like)
	if first.IsAlreadyLike || len(first.Rewards) != 1 || first.CommonResponse.UpdatedData.ShowcaseLike.GetRewardLikeCount() != 29 {
		t.Fatal("first like did not spend a heart and award medal")
	}
	if got := profileCall(t, client.Like, like); !got.IsAlreadyLike || len(got.Rewards) != 0 {
		t.Fatal("repeated like rewarded")
	}
	if got := profileCall(t, client.Get, &papi.ShowcaseGetRequest{UserId: pid}); !got.ShowcaseInfos[0].IsLiked {
		t.Fatal("like not visible")
	}
	// Previously received likes are delivered once, up to ten medals.
	day := (time.Now().Unix() + 9*3600) / 86400
	if err := opuser.AddSocialReward(ctx, testConfig.TestUserSuid, day-1, opuser.DailySocialRewards{Likes: 12}); err != nil {
		t.Fatal(err)
	}
	home := papi.NewHomeClient(testConfig.GrpcConn)
	payout := profileCall(t, home.Enter, &papi.HomeEnterRequest{}).ShowcaseLikedRewardResultInfo
	if payout.GetLikedCount() != 12 || len(payout.GetRewards()) != 1 || payout.Rewards[0].Amount != 10 {
		t.Fatalf("incorrect incoming-like payout: %v", payout)
	}
	if again := profileCall(t, home.Enter, &papi.HomeEnterRequest{}); again.ShowcaseLikedRewardResultInfo != nil {
		t.Fatal("duplicate incoming-like payout")
	}
	row.IsOpen = false
	if err := opuser.UpsertUserShowcase(ctx, owner, row); err != nil {
		t.Fatal(err)
	}
	if got := profileCall(t, client.Display, &papi.ShowcaseDisplayRequest{UserId: pid, Number: 1}); got.IsViewable || got.LayoutInfo != nil {
		t.Fatal("private case exposed")
	}
}
func TestBuddyMultiplayerScenario(t *testing.T) {
	setupTestUser(t)
	ctx := t.Context()
	sid, pid, _ := socialTestAccount(t)
	deck := questStartDeck(t, 1000000)
	positions, err := opuser.FindUserDeckPositions(ctx, testConfig.TestUserSuid, deck)
	if err != nil {
		t.Fatal(err)
	}
	// Choose a real card from the lender and render its authoritative stats even
	// when both managers own the same master card.
	lender, err := opuser.FindUser(ctx, sid)
	if err != nil {
		t.Fatal(err)
	}
	lender.BuddyCardId = positions[0].CardId
	if err := opuser.UpsertUser(ctx, sid, lender); err != nil {
		t.Fatal(err)
	}
	if err := opuser.SaveFriendEdge(ctx, testConfig.TestUserSuid, sid, true); err != nil {
		t.Fatal(err)
	}
	roster := profileCall(t, papi.NewDeckClient(testConfig.GrpcConn).BuddyList, &papi.Empty{})
	if len(roster.FriendBuddyUserCardInfos) != 1 || roster.FriendBuddyUserCardInfos[0].GetUserCard().GetCardId() != lender.BuddyCardId {
		t.Fatal("friend buddy missing")
	}
	raw, err := proto.Marshal(&papi.UserDeckPosition{Position: positions[0].Position, CardId: lender.BuddyCardId, BuddyUserId: pid})
	if err != nil {
		t.Fatal(err)
	}
	borrowed := new(ptransaction.UserDeckPosition)
	if err := proto.Unmarshal(raw, borrowed); err != nil {
		t.Fatal(err)
	}
	areas, quests := questCatalogFixture(t)
	q := quests[questAreasOfType(areas, penum.AreaType_AreaType_Main)[0].QuestIds[0]]
	quest := papi.NewQuestClient(testConfig.GrpcConn)
	rr := []*ptransaction.UserDeckPosition{borrowed}
	if got := profileCall(t, quest.ListAsset, &papi.QuestListAssetRequest{QuestId: q.Id, DeckNumber: deck, UserBuddyDeckPositions: rr}); len(got.CharacterAssets) < 5 {
		t.Fatal("incomplete rental assets")
	}
	live := profileCall(t, quest.Start, &papi.QuestStartRequest{QuestId: q.Id, DeckNumber: deck, PlayCount: 1, UserBuddyDeckPositions: rr, IsSkip: true})
	if !slices.ContainsFunc(live.Result.UserInfos[0].UserDeck.Cards, func(c *papi.LiveDeckCard) bool { return c.IsBuddy && c.IsFriendBuddy && c.CardId == lender.BuddyCardId }) || live.CommonResponse.UpdatedData.Buddy.GetDailyRentalAmount() != 1 {
		t.Fatal("rental not recorded in simulation and wallet")
	}
	if slices.ContainsFunc(live.Reward.RewardCards, func(c *papi.QuestRewardCard) bool { return c.CardId == lender.BuddyCardId }) {
		t.Fatal("rental received card progression")
	}
}
