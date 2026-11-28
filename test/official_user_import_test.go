package test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"github.com/vertesan/solis-server/internal/db/transaction"
	userlogic "github.com/vertesan/solis-server/internal/makino/user"
	"github.com/vertesan/solis-server/internal/makino/usertransfer"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/proto/ptransaction"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"google.golang.org/protobuf/proto"
)

// Only the configured test account is used. Preserve any existing records even
// on a failed test, and do not delete or modify its photo directory.
func TestOfficialUserImportScenario(t *testing.T) {
	ctx := context.Background()
	t.Setenv("SOLIS_RESOURCE_DIR", t.TempDir())
	type savedDocument struct {
		collection string
		raw        bson.Raw
	}
	var previous []savedDocument
	if err := opuser.ReadUserDocuments(ctx, testConfig.TestUserSuid, func(collection string, raw bson.Raw) error {
		previous = append(previous, savedDocument{collection, raw})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	clear := func() error {
		return transaction.WithTransaction(ctx, func(ctx context.Context) (any, error) {
			return nil, opuser.DeleteAllUserData(ctx, testConfig.TestUserSuid)
		})
	}
	t.Cleanup(func() {
		if err := transaction.WithTransaction(ctx, func(ctx context.Context) (any, error) {
			if err := opuser.DeleteAllUserData(ctx, testConfig.TestUserSuid); err != nil {
				return nil, err
			}
			for _, entry := range previous {
				if err := opuser.InsertUserDocument(ctx, entry.collection, testConfig.TestUserSuid, entry.raw); err != nil {
					return nil, err
				}
			}
			return nil, nil
		}); err != nil {
			t.Errorf("restore configured account: %v", err)
		}
	})
	if err := clear(); err != nil {
		t.Fatal(err)
	}
	if err := userlogic.CreateUser(ctx, testConfig.TestUserPublicId, testConfig.TestUserSuid, testConfig.TestUserPass); err != nil {
		t.Fatal(err)
	}
	auth, err := opuser.GetUserAuthByServerId(ctx, testConfig.TestUserSuid)
	if err != nil {
		t.Fatal(err)
	}
	user, err := opuser.FindUser(ctx, testConfig.TestUserSuid)
	if err != nil {
		t.Fatal(err)
	}
	profile, err := opuser.FindUserProfile(ctx, testConfig.TestUserSuid)
	if err != nil {
		t.Fatal(err)
	}
	cards, err := opuser.FindAllUserCards(ctx, testConfig.TestUserSuid)
	if err != nil {
		t.Fatal(err)
	}
	characters, err := opuser.FindAllUserCharacters(ctx, testConfig.TestUserSuid)
	if err != nil {
		t.Fatal(err)
	}
	if len(cards) < 2 || len(characters) == 0 {
		t.Fatal("configured fixture must have starter cards and characters")
	}
	selected := cards[:1]
	user.BuddyCardId = selected[0].CardId
	profile.FavoriteCardId = selected[0].CardId
	user.DivisionId, user.FirstDivisionId = "official-division", "official-division"
	user.GuildId = "guild-02"
	characters[0].InActivity = true
	snapshot := &usertransfer.OfficialSnapshot{
		CapturedAt: time.Now(), UserPublic: &ptransaction.UserPublic{PublicUserId: auth.PublicUserId, ServerUserId: auth.ServerUserId},
		UserGet: &papi.UserGetResponse{
			User: user, Profile: profile, Cards: selected, Characters: characters,
			Balance: &ptransaction.UserBalance{FreeBalance: 123, PaidBalance: 456},
			Points:  []*ptransaction.UserPoint{{Amount: 9007199254740993}},
			Photos: []*ptransaction.UserPhoto{{PhotoId: "import-test-photo", AssetId: "import-test-image", Level: 120, Rarity: 5, IsDreamBase: true, DreamMaterialPhotoLevel: 100,
				Abilities: []*ptransaction.UserPhotoAbility{{PhotoAbilityId: "import-test-ability", EffectValue: 9007199254740993}}}},
			Loves: []*ptransaction.UserLove{{LoveId: "love-23-0514", HiddenFavorability: 42, IsReadingStory: true}},
		},
		HomeEnter: &papi.HomeEnterResponse{CurrentMainAreaId: "area-main-001", LessonProgress: &papi.ActivityLessonProgress{RewardGoldAmount: 999}},
	}
	before := proto.Clone(snapshot.UserGet)
	if _, err := usertransfer.ImportOfficial(ctx, snapshot, usertransfer.OfficialImportOptions{}); err == nil {
		t.Fatal("existing identity was overwritten")
	}
	if err := clear(); err != nil {
		t.Fatal(err)
	}
	bad := *snapshot
	bad.UserGet = proto.Clone(snapshot.UserGet).(*papi.UserGetResponse)
	bad.UserGet.Cards = append(bad.UserGet.Cards, proto.Clone(selected[0]).(*ptransaction.UserCard))
	if _, err := usertransfer.ImportOfficial(ctx, &bad, usertransfer.OfficialImportOptions{}); err == nil {
		t.Fatal("duplicate inventory identity was accepted")
	}
	if _, err := opuser.GetUserAuthByServerId(ctx, testConfig.TestUserSuid); !errors.Is(err, mongo.ErrNoDocuments) {
		t.Fatal("invalid snapshot partially created user")
	}
	itemSnapshot := *snapshot
	itemSnapshot.UserGet = proto.Clone(snapshot.UserGet).(*papi.UserGetResponse)
	itemSnapshot.UserGet.Items = []*ptransaction.UserItem{
		{ItemId: "item-card_enhance", Amount: 5, ExpiredTime: 100},
		{ItemId: "item-card_enhance", Amount: 5, ExpiredTime: 200},
	}
	if _, err := usertransfer.ImportOfficial(ctx, &itemSnapshot, usertransfer.OfficialImportOptions{DryRun: true}); err != nil {
		t.Fatalf("distinct expiration buckets rejected: %v", err)
	}
	itemSnapshot.UserGet.Items[1].ExpiredTime = 100
	itemSnapshot.UserGet.Items[1].Amount = 6
	if _, err := usertransfer.ImportOfficial(ctx, &itemSnapshot, usertransfer.OfficialImportOptions{DryRun: true}); err == nil {
		t.Fatal("duplicate item expiration key with different amount accepted")
	}
	if _, err := usertransfer.ImportOfficial(ctx, snapshot, usertransfer.OfficialImportOptions{DryRun: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := opuser.GetUserAuthByServerId(ctx, testConfig.TestUserSuid); !errors.Is(err, mongo.ErrNoDocuments) {
		t.Fatal("dry-run created a user")
	}
	result, err := usertransfer.ImportOfficial(ctx, snapshot, usertransfer.OfficialImportOptions{Password: testConfig.TestUserPass})
	if err != nil {
		t.Fatal(err)
	}
	if result.PublicUserID != auth.PublicUserId || result.ServerUserID != auth.ServerUserId || result.Password != testConfig.TestUserPass || len(result.Warnings) == 0 {
		t.Fatal("import result lost identity or diagnostics")
	}
	importedAuth, err := opuser.GetUserAuthByServerId(ctx, testConfig.TestUserSuid)
	if err != nil {
		t.Fatal(err)
	}
	if importedAuth.FirebaseId == auth.FirebaseId || len(importedAuth.RefreshTokens) == 0 || importedAuth.RefreshTokens[0] == auth.RefreshTokens[0] {
		t.Fatal("import reused old authentication state")
	}
	importedCards, err := opuser.FindAllUserCards(ctx, testConfig.TestUserSuid)
	if err != nil {
		t.Fatal(err)
	}
	if len(importedCards) != 1 || !proto.Equal(importedCards[0], selected[0]) {
		t.Fatal("import retained starter cards or changed imported card")
	}
	items, err := opuser.FindAllUserItems(ctx, testConfig.TestUserSuid)
	if err != nil || len(items) != 0 {
		t.Fatalf("empty official inventory retained starter items: %v", err)
	}
	points, err := opuser.FindAllUserPoints(ctx, testConfig.TestUserSuid)
	if err != nil || len(points) != 1 || points[0].Amount != 9007199254740993 {
		t.Fatal("integer precision was not retained")
	}
	photo, err := opuser.FindUserPhoto(ctx, testConfig.TestUserSuid, "import-test-photo")
	if err != nil || photo.IsDreamBase || photo.Abilities[0].EffectValue != 9007199254740993 {
		t.Fatalf("Dream fallback lost photo stats: %v", err)
	}
	loveState, err := opuser.FindUserLoveState(ctx, testConfig.TestUserSuid, "love-23-0514")
	if err != nil || !loveState.Registered || loveState.Exp != 0 {
		t.Fatalf("missing love runtime was not initialized: %v", err)
	}
	importedUser, err := opuser.FindUser(ctx, testConfig.TestUserSuid)
	if err != nil || importedUser.GuildId != "guild-02" || importedUser.DivisionId == "official-division" || importedUser.InviteHostUserId != "" {
		t.Fatalf("private-server user policy not applied: %v", err)
	}
	importedCharacters, err := opuser.FindAllUserCharacters(ctx, testConfig.TestUserSuid)
	if err != nil {
		t.Fatal(err)
	}
	for _, character := range importedCharacters {
		if character.InActivity {
			t.Fatal("character remained in an unavailable activity")
		}
	}
	lesson, err := opuser.FindUserLessonProgress(ctx, testConfig.TestUserSuid)
	if err != nil || lesson.RewardGoldAmount != 0 {
		t.Fatalf("pending official rewards were duplicated: %v", err)
	}
	if !proto.Equal(before, snapshot.UserGet) {
		t.Fatal("import modified its source snapshot")
	}
	if !strings.Contains(strings.Join(result.Warnings, " "), "Dream") {
		t.Fatal("lossy Dream conversion not reported")
	}
}
