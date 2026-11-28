package usertransfer

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/vertesan/solis-server/internal/db/model/user/umodel"
	"github.com/vertesan/solis-server/internal/db/model/user/uname"
	"github.com/vertesan/solis-server/internal/db/store/opmaster"
	"github.com/vertesan/solis-server/internal/db/store/opsolis"
	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"github.com/vertesan/solis-server/internal/db/transaction"
	"github.com/vertesan/solis-server/internal/makino/moshikoi"
	userlogic "github.com/vertesan/solis-server/internal/makino/user"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/proto/penum"
	"github.com/vertesan/solis-server/internal/proto/ptransaction"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
)

type OfficialImportOptions struct {
	PublicUserID string
	ServerUserID string
	Password     string
	DryRun       bool
}

// These are the client-facing protobuf collections, not a map of arbitrary
// archive-supplied collection names. Unsupported server-only state is seeded by
// CreateUser and explicitly reported instead of pretending this is a full save.
var officialUserCollections = map[string]string{
	"user": uname.User, "items": uname.UserItem, "cards": uname.UserCard,
	"characters": uname.UserCharacter, "costumes": uname.UserCostume,
	"accessories": uname.UserAccessory, "photos": uname.UserPhoto,
	"decks": uname.UserDeck, "deckPositions": uname.UserDeckPosition,
	"stories": uname.UserStory, "points": uname.UserPoint, "staffs": uname.UserStaff,
	"messages": uname.UserMessage, "telephones": uname.UserTelephone,
	"missions": uname.UserMission, "profile": uname.UserProfile, "emblems": uname.UserEmblem,
	"characterMusics": uname.UserCharacterMusic, "balance": uname.UserBalance,
	"totalCount": uname.UserTotalCount, "areas": uname.UserArea, "quests": uname.UserQuest,
	"homeTalks": uname.UserHomeTalk, "photoReport": uname.UserPhotoReport,
	"cardSupports": uname.UserCardSupport, "messageSchedules": uname.UserMessageSchedule,
	"notifications": uname.UserNotification, "hierarchy": uname.UserHierarchy,
	"tutorials": uname.UserTutorial, "homePositions": uname.UserHomePosition,
	"musics": uname.UserMusic, "decorations": uname.UserDecoration,
	"photoRecipes": uname.UserPhotoRecipe, "buddy": uname.UserBuddy,
	"invite": uname.UserInvite, "hairs": uname.UserHair,
	"activityFanEventProgress": uname.UserActivityFanEventProgress,
	"loves":                    uname.UserLove, "leagueDeckPositions": uname.UserLeagueDeckPosition,
	"duties": uname.UserDuty, "dutyPoints": uname.UserDutyPoint, "company": uname.UserCompany,
	"showcases": uname.UserShowcase, "showcaseLike": uname.UserShowcaseLike,
	"showcaseMusics": uname.UserShowcaseMusic, "showcaseToys": uname.UserShowcaseToy,
	"showcaseMysets": uname.UserShowcaseMyset, "tourAreas": uname.UserTourArea,
	"photoPoses": uname.UserPhotoPose, "staffTrainingReset": uname.UserStaffTrainingReset,
	"excursionGazeReactions": uname.UserExcursionGazeReaction,
}

var officialHomeCollections = map[string]string{
	"fanEventInfo": uname.UserFanEventInfo, "promotionInfo": uname.UserPromotionInfo,
	"refreshInfo": uname.UserRefreshInfo, "lessonProgress": uname.UserLessonProgress,
	"lessonInfo": uname.UserLessonInfo, "eventStoryInfos": uname.UserEventStoryInfo,
	"photoActivities": uname.UserPhotoActivity, "photoMusics": uname.UserPhotoMusic,
	"photoStages": uname.UserPhotoStage, "extraStoryPartInfos": uname.UserExtraStoryPartInfo,
	"photoExpressions": uname.UserPhotoExpression,
}

// Match the identity filters in opuser; protobuf declaration order is not a
// database-key contract. In particular item expiration is part of its key.
var officialRecordKeys = map[string][]string{
	uname.UserItem: {"itemId", "expiredTime"}, uname.UserCard: {"cardId"},
	uname.UserCharacter: {"characterId"}, uname.UserCostume: {"costumeId"},
	uname.UserAccessory: {"accessoryId"}, uname.UserPhoto: {"photoId"},
	uname.UserDeck: {"number"}, uname.UserDeckPosition: {"number", "position"},
	uname.UserStory: {"storyId"}, uname.UserPoint: {"pointType"}, uname.UserStaff: {"parameterType"},
	uname.UserMessage: {"messageId"}, uname.UserTelephone: {"telephoneId"},
	uname.UserMission: {"missionId"}, uname.UserEmblem: {"emblemId"},
	uname.UserCharacterMusic: {"characterId", "musicId"}, uname.UserArea: {"areaId"},
	uname.UserQuest: {"questId"}, uname.UserHomeTalk: {"homeTalkId"},
	uname.UserCardSupport: {"number"}, uname.UserMessageSchedule: {"messageId"},
	uname.UserNotification: {"notificationType"}, uname.UserTutorial: {"tutorialType"},
	uname.UserHomePosition: {"homePositionType"}, uname.UserMusic: {"musicId"},
	uname.UserDecoration: {"decorationId"}, uname.UserPhotoRecipe: {"photoRecipeId"},
	uname.UserHair: {"hairId"}, uname.UserLove: {"loveId"},
	uname.UserLeagueDeckPosition: {"leagueSeasonId", "deckType", "position"},
	uname.UserDuty:               {"dutyId"}, uname.UserDutyPoint: {"dutyPointId"},
	uname.UserShowcase: {"number"}, uname.UserShowcaseMusic: {"showcaseMusicId"},
	uname.UserShowcaseToy: {"showcaseToyId"}, uname.UserShowcaseMyset: {"number"},
	uname.UserTourArea: {"tourId"}, uname.UserPhotoPose: {"photoPoseId"},
	uname.UserExcursionGazeReaction: {"characterId", "excursionPlaceId", "gazeReactionNumber"},
	uname.UserEventStoryInfo:        {"id"}, uname.UserPhotoActivity: {"photoActivityId"},
	uname.UserPhotoMusic: {"musicId"}, uname.UserPhotoStage: {"stageId"},
	uname.UserExtraStoryPartInfo: {"id"}, uname.UserPhotoExpression: {"photoExpressionId"},
}

// ImportOfficial requires an initialized local database and exclusive resource
// ownership (the CLI enforces that the server is stopped). It only creates a new
// account; existing identities or orphaned records are never overwritten.
func ImportOfficial(ctx context.Context, snapshot *OfficialSnapshot, opts OfficialImportOptions) (*ImportResult, error) {
	if snapshot == nil || snapshot.UserPublic == nil || snapshot.UserGet == nil || snapshot.HomeEnter == nil {
		return nil, errors.New("official archive requires identity, User/Get and Home/Enter responses")
	}
	if snapshot.UserGet.User == nil || snapshot.UserGet.Profile == nil || snapshot.UserGet.Balance == nil {
		return nil, errors.New("official User/Get is missing user, profile, or balance")
	}
	if other := snapshot.UserGet.UserPublic; other != nil && !proto.Equal(other, snapshot.UserPublic) {
		return nil, errors.New("official snapshot contains conflicting user identities")
	}
	publicID, serverID := snapshot.UserPublic.PublicUserId, snapshot.UserPublic.ServerUserId
	if opts.PublicUserID != "" {
		publicID = opts.PublicUserID
	}
	if opts.ServerUserID != "" {
		serverID = opts.ServerUserID
	}
	if !regexp.MustCompile(`^[A-Z0-9]{8}$`).MatchString(publicID) {
		return nil, errors.New("official import requires an eight-character uppercase alphanumeric public ID; use --id to override")
	}
	parsed, err := uuid.Parse(serverID)
	if err != nil || parsed.String() != serverID {
		return nil, errors.New("official import requires a canonical server UUID; use --suid to override")
	}
	if opts.Password != "" && !regexp.MustCompile(`^[a-zA-Z0-9]{8,16}$`).MatchString(opts.Password) {
		return nil, errors.New("local password must contain 8 to 16 alphanumeric characters")
	}
	count, err := opuser.CountUserAuthByPublicOrServerUserId(ctx, publicID, serverID)
	if err != nil {
		return nil, err
	}
	if count != 0 {
		return nil, errors.New("target public or server user ID already exists; select unused --id/--suid values")
	}
	if err := opuser.CheckUserStorageEmpty(ctx, serverID); err != nil {
		return nil, err
	}
	if err := opuser.CheckUnregisteredUserCollections(ctx, serverID); err != nil {
		return nil, err
	}
	photoDir, err := photoDirectory(publicID, false)
	if err != nil {
		return nil, err
	}
	if _, err := os.Lstat(photoDir); err == nil {
		return nil, errors.New("destination photo directory already exists; imports never reuse another account's files")
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	data := proto.Clone(snapshot.UserGet).(*papi.UserGetResponse)
	home := proto.Clone(snapshot.HomeEnter).(*papi.HomeEnterResponse)
	if err := validateOfficialInventory(ctx, data); err != nil {
		return nil, err
	}
	result := &ImportResult{PublicUserID: publicID, ServerUserID: serverID, Warnings: []string{
		"Minimal official snapshot: photo image bytes, gifts, histories, market stock, salary/birthday accounting and login-bonus claims are not included; missing runtime state uses local defaults.",
		"Shop, gacha, event rotation, division and competitive records use local server state. Union membership is retained when the guild exists locally.",
		"Company rewards through imported progress are treated as already claimed because official claim history is unavailable.",
	}}
	if snapshot.MasterVersion != "" {
		profile, err := opsolis.FindServerProfile(ctx)
		if err != nil {
			return nil, fmt.Errorf("read local master version: %w", err)
		}
		if profile.MasterVersion != snapshot.MasterVersion {
			result.Warnings = append(result.Warnings, "The source and local master versions differ; inventory IDs were checked, but derived values may change under local rules.")
		}
	}
	now := time.Now().UnixMilli()
	normalizeOfficialState(data, home, now, result)
	if data.User.GuildId != "" {
		if _, err := opmaster.FindGuild(ctx, data.User.GuildId); errors.Is(err, mongo.ErrNoDocuments) {
			result.Warnings = append(result.Warnings, "The source guild is absent from the local master; the account can choose a local union.")
			data.User.GuildId = ""
			data.User.LastGuildCheckTime = 0
		} else if err != nil {
			return nil, fmt.Errorf("check imported union membership: %w", err)
		}
	}
	divisions, err := opsolis.FindAllDivisions(ctx)
	if err != nil {
		return nil, fmt.Errorf("read local division: %w", err)
	}
	if len(divisions) == 0 {
		return nil, errors.New("local server has no division; initialize the server before importing")
	}
	data.User.DivisionId, data.User.FirstDivisionId = divisions[0].Id, divisions[0].Id
	collections, err := officialDocuments(serverID, data, officialUserCollections)
	if err != nil {
		return nil, err
	}
	homeCollections, err := officialDocuments(serverID, home, officialHomeCollections)
	if err != nil {
		return nil, err
	}
	collections = append(collections, homeCollections...)
	for _, collection := range collections {
		result.Documents += len(collection.documents)
	}
	if opts.DryRun {
		return result, nil
	}
	password := opts.Password
	if password == "" {
		var random [8]byte
		if _, err := rand.Read(random[:]); err != nil {
			return nil, errors.New("generate local import password failed")
		}
		password = hex.EncodeToString(random[:])
	}
	err = transaction.WithTransaction(ctx, func(ctx context.Context) (any, error) {
		if err := opuser.CheckUserStorageEmpty(ctx, serverID); err != nil {
			return nil, err
		}
		if err := userlogic.CreateUser(ctx, publicID, serverID, password); err != nil {
			return nil, err
		}
		for _, collection := range collections {
			if err := opuser.DeleteUserCollection(ctx, collection.name, serverID); err != nil {
				return nil, err
			}
			for _, raw := range collection.documents {
				if err := opuser.InsertUserDocument(ctx, collection.name, serverID, raw); err != nil {
					return nil, err
				}
			}
		}
		currentArea, err := opuser.FindUserCurrentQuestArea(ctx, serverID)
		if err != nil {
			return nil, err
		}
		if home.CurrentMainAreaId != "" {
			currentArea.CurrentMainAreaId = home.CurrentMainAreaId
		}
		if home.CurrentTowerQuestId != "" {
			currentArea.CurrentTowerQuestId = home.CurrentTowerQuestId
		}
		if err := opuser.UpsertUserCurrentQuestArea(ctx, currentArea); err != nil {
			return nil, err
		}
		if home.UnlockedShowcaseNumbers != nil {
			if err := opuser.UpsertUserUnlockedShowcaseNumber(ctx, &umodel.UserUnlockedShowcaseNumber{SUID: serverID, Numbers: slices.Clone(home.UnlockedShowcaseNumbers)}); err != nil {
				return nil, err
			}
		}
		for _, love := range data.Loves {
			if !slices.Contains(moshikoi.SupportedLoveIDs(), love.LoveId) {
				continue
			}
			if err := opuser.UpsertUserLoveState(ctx, &umodel.UserLoveState{
				SUID: serverID, LoveID: love.LoveId, Registered: true, PlayerName: data.User.Name,
				LastLessonRewardTime: now, LastPlayTime: now, StoryEpisodeIDs: []string{moshikoi.FirstEpisodeID(love.LoveId)},
			}); err != nil {
				return nil, err
			}
		}
		if err := opuser.RestoreUserRankings(ctx, serverID); err != nil {
			return nil, err
		}
		return nil, initializeOfficialCompanyClaims(ctx, serverID, data)
	})
	if err != nil {
		return nil, fmt.Errorf("import official account: %w", err)
	}
	result.Password = password
	return result, nil
}

type officialCollection struct {
	name      string
	documents []bson.Raw
}

func officialDocuments(suid string, source proto.Message, mapping map[string]string) ([]officialCollection, error) {
	message := source.ProtoReflect()
	fields := message.Descriptor().Fields()
	var result []officialCollection
	for i := 0; i < fields.Len(); i++ {
		field := fields.Get(i)
		collection, ok := mapping[field.JSONName()]
		if !ok || !field.IsList() && !message.Has(field) {
			continue
		}
		entry := officialCollection{name: collection}
		var values []protoreflect.Message
		if field.IsList() {
			list := message.Get(field).List()
			for i := 0; i < list.Len(); i++ {
				values = append(values, list.Get(i).Message())
			}
		} else {
			values = append(values, message.Get(field).Message())
		}
		seen := make(map[string]bool)
		for _, value := range values {
			if !value.IsValid() {
				return nil, fmt.Errorf("%s contains a null record", field.JSONName())
			}
			if field.IsList() {
				keyNames := officialRecordKeys[collection]
				if len(keyNames) == 0 {
					return nil, fmt.Errorf("official import has no identity mapping for %s", collection)
				}
				var key []string
				for _, name := range keyNames {
					keyField := value.Descriptor().Fields().ByJSONName(name)
					if keyField == nil {
						return nil, fmt.Errorf("official import identity field %s is missing from %s", name, collection)
					}
					part := value.Get(keyField).String()
					if keyField.Kind() == protoreflect.StringKind && part == "" {
						return nil, fmt.Errorf("%s has an empty %s", field.JSONName(), keyField.JSONName())
					}
					key = append(key, part)
				}
				identity := fmt.Sprintf("%q", key)
				if seen[identity] {
					return nil, fmt.Errorf("%s contains duplicate record keys", field.JSONName())
				}
				seen[identity] = true
			}
			var buffer bytes.Buffer
			encoder := bson.NewEncoder(bson.NewDocumentWriter(&buffer))
			encoder.UseJSONStructTags()
			encoder.NilSliceAsEmpty()
			if err := encoder.Encode(value.Interface()); err != nil {
				return nil, fmt.Errorf("encode %s: %w", collection, err)
			}
			var document bson.D
			if err := bson.Unmarshal(buffer.Bytes(), &document); err != nil {
				return nil, err
			}
			document = append(document, bson.E{Key: "SUID", Value: suid})
			raw, err := bson.Marshal(document)
			if err != nil {
				return nil, err
			}
			entry.documents = append(entry.documents, bson.Raw(raw))
		}
		result = append(result, entry)
	}
	return result, nil
}

func normalizeOfficialState(data *papi.UserGetResponse, home *papi.HomeEnterResponse, now int64, result *ImportResult) {
	data.User.InviteHostUserId = ""
	data.User.DivisionMovedTime = 0
	data.User.LastLoginTime = now
	if data.StaffTrainingReset != nil {
		data.StaffTrainingReset.StaffTrainingResetCount = 0
	}
	for _, character := range data.Characters {
		if character != nil {
			character.InActivity, character.StaminaUpdatedTime = false, now
		}
	}
	if home.FanEventInfo != nil {
		home.FanEventInfo.ActiveFanEvent, home.FanEventInfo.CampaignEffects = nil, nil
	}
	if home.PromotionInfo != nil {
		home.PromotionInfo.ActivePromotion, home.PromotionInfo.CampaignEffects = nil, nil
	}
	if home.RefreshInfo != nil {
		home.RefreshInfo.ActiveRefresh, home.RefreshInfo.CampaignEffects = nil, nil
	}
	// User/Get contains already settled inventory. Reset pending idle rewards
	// rather than accidentally duplicating them or accumulating from an old date.
	if progress := home.LessonProgress; progress != nil {
		progress.RewardGoldAmount, progress.RewardManagerExpAmount, progress.RewardCardEnhanceItemAmount = 0, 0, 0
		progress.LastReceiveTime, progress.MaxRewardTime, progress.DailyPromoteCount = now, now+int64(12*time.Hour/time.Millisecond), 0
	}
	for _, love := range data.Loves {
		if love != nil {
			love.IsReadingStory = false
		}
	}
	for _, message := range data.Messages {
		if message != nil && message.MessageStatusType != penum.MessageStatusType_MessageStatusType_Finished {
			message.SelectMessageDetailIds = nil
		}
	}
	hasDream := false
	for _, photo := range data.Photos {
		if photo != nil && photo.IsDreamBase {
			hasDream = true
			photo.IsDreamBase, photo.DreamMaterialPhotoLevel, photo.DreamMaterialPhotoRarity, photo.DreamMaterialPhotoRecipeId = false, 0, 0, ""
		}
	}
	if len(data.Photos) > 0 {
		result.Warnings = append(result.Warnings, "Photo stats are preserved, but this minimal snapshot has no image bytes; images will be unavailable until imported separately.")
	}
	if hasDream {
		result.Warnings = append(result.Warnings, "Dream stage definitions are unavailable: achieved photo stats are retained, but generated-area markers are cleared.")
	}
	if len(data.Loves) > 0 {
		result.Warnings = append(result.Warnings, "Moshikoi endings/favorability are retained; EXP, player name, current route and save slots are unavailable and reset locally.")
	}
	if len(data.Showcases) > 0 || len(data.ShowcaseMysets) > 0 {
		for _, myset := range data.ShowcaseMysets {
			if myset != nil {
				myset.IsSave = false
			}
		}
		result.Warnings = append(result.Warnings, "Showcase goods and slot metadata are retained, but layouts, covers and saved presets are unavailable.")
	}
	result.Warnings = append(result.Warnings, "Active activities and pending lesson rewards are reset; unfinished messages restart from the beginning.")
}

func validateOfficialInventory(ctx context.Context, data *papi.UserGetResponse) error {
	if data.User.ManagerLevel <= 0 || data.Balance.FreeBalance < 0 || data.Balance.PaidBalance < 0 {
		return errors.New("official snapshot has an invalid manager level or balance")
	}
	// Inventory references must exist locally before any user is created. An old
	// or customized master can differ in version, so compare IDs, not just tags.
	checks := []struct {
		name string
		ids  []string
		load func() ([]string, error)
	}{
		{"cards", collectOfficialIDs(data.Cards, (*ptransaction.UserCard).GetCardId), func() ([]string, error) {
			rows, err := opmaster.FindAllCards(ctx)
			return collectOfficialMasterIDs(rows), err
		}},
		{"characters", collectOfficialIDs(data.Characters, (*ptransaction.UserCharacter).GetCharacterId), func() ([]string, error) {
			rows, err := opmaster.FindAllCharacters(ctx)
			return collectOfficialMasterIDs(rows), err
		}},
		{"costumes", collectOfficialIDs(data.Costumes, (*ptransaction.UserCostume).GetCostumeId), func() ([]string, error) {
			rows, err := opmaster.FindAllCostumes(ctx)
			return collectOfficialMasterIDs(rows), err
		}},
		{"hairs", collectOfficialIDs(data.Hairs, (*ptransaction.UserHair).GetHairId), func() ([]string, error) {
			rows, err := opmaster.FindAllHairs(ctx)
			return collectOfficialMasterIDs(rows), err
		}},
		{"items", collectOfficialIDs(data.Items, (*ptransaction.UserItem).GetItemId), func() ([]string, error) {
			rows, err := opmaster.FindAllItems(ctx)
			return collectOfficialMasterIDs(rows), err
		}},
		{"accessories", collectOfficialIDs(data.Accessories, (*ptransaction.UserAccessory).GetAccessoryId), func() ([]string, error) {
			rows, err := opmaster.FindAllAccessories(ctx)
			return collectOfficialMasterIDs(rows), err
		}},
	}
	for _, check := range checks {
		if len(check.ids) == 0 {
			continue
		}
		ids, err := check.load()
		if err != nil {
			return fmt.Errorf("validate official %s against local master: %w", check.name, err)
		}
		known := make(map[string]bool, len(ids))
		for _, id := range ids {
			known[id] = true
		}
		for _, id := range check.ids {
			if !known[id] {
				return fmt.Errorf("official %s references missing local master ID %q; update local master before importing", check.name, id)
			}
		}
	}
	cards := make(map[string]bool)
	photos := make(map[string]bool)
	accessories := make(map[string]bool)
	for _, card := range data.Cards {
		cards[card.GetCardId()] = true
	}
	for _, photo := range data.Photos {
		photos[photo.GetPhotoId()] = true
	}
	for _, accessory := range data.Accessories {
		accessories[accessory.GetAccessoryId()] = true
	}
	for _, id := range []string{data.User.BuddyCardId, data.Profile.FavoriteCardId} {
		if id != "" && !cards[id] {
			return errors.New("official profile or buddy references an unowned card")
		}
	}
	if id := data.Profile.FavoritePhotoId; id != "" && !photos[id] {
		return errors.New("official profile references an unowned photo")
	}
	for _, slot := range data.CardSupports {
		if slot != nil && slot.CardId != "" && !cards[slot.CardId] {
			return errors.New("official level-assist slot references an unowned card")
		}
	}
	for _, position := range data.DeckPositions {
		if position == nil {
			return errors.New("official deckPositions contains a null record")
		}
		if position.CardId != "" && !cards[position.CardId] {
			return errors.New("official deck references an unowned card")
		}
		for _, id := range position.PhotoIds {
			if !photos[id] {
				return errors.New("official deck references an unowned photo")
			}
		}
		for _, id := range []string{position.Part1AccessoryId, position.Part2AccessoryId} {
			if id != "" && !accessories[id] {
				return errors.New("official deck references an unowned accessory")
			}
		}
	}
	return nil
}

func collectOfficialIDs[T any](rows []*T, get func(*T) string) []string {
	ids := make([]string, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, get(row))
	}
	return ids
}

func collectOfficialMasterIDs[T interface{ GetId() string }](rows []T) []string {
	ids := make([]string, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.GetId())
	}
	return ids
}

func initializeOfficialCompanyClaims(ctx context.Context, suid string, data *papi.UserGetResponse) error {
	if data.Company == nil {
		return nil
	}
	state := &umodel.UserCompanyRewardState{SUID: suid, ReceivedEnjoyCharacterLevelKeys: make(map[string][]int32)}
	grades, err := opmaster.FindAllCompanyGrades(ctx)
	if err != nil {
		return err
	}
	point := data.Company.EnjoyPoint + data.Company.TrustPoint + data.Company.SalaryPoint
	for _, grade := range grades {
		if grade.GetRequiredPoint() <= point {
			state.ReceivedGradeIds = append(state.ReceivedGradeIds, grade.GetId())
		}
	}
	trust, err := opmaster.FindAllCompanyTrustLevels(ctx)
	if err != nil {
		return err
	}
	for _, level := range trust {
		if level.GetRequiredPoint() <= data.Company.TrustPoint {
			state.ReceivedTrustLevelKeys = append(state.ReceivedTrustLevelKeys, level.GetLevelKey())
		}
	}
	levels, err := opmaster.FindAllCompanyEnjoyCharacterLevels(ctx)
	if err != nil {
		return err
	}
	for _, character := range data.Characters {
		for _, level := range levels {
			if level.GetRequiredPoint() <= character.GetCompanyEnjoyPoint() {
				state.ReceivedEnjoyCharacterLevelKeys[character.GetCharacterId()] = append(state.ReceivedEnjoyCharacterLevelKeys[character.GetCharacterId()], level.GetLevelKey())
			}
		}
	}
	return opuser.UpsertUserCompanyRewardState(ctx, state)
}
