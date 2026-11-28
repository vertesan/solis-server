package viber

import (
	"context"
	"errors"
	"sort"
	"time"

	"github.com/vertesan/solis-server/internal/db/store/opmaster"
	"github.com/vertesan/solis-server/internal/db/store/opuser"
	usercard "github.com/vertesan/solis-server/internal/makino/user/card"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/proto/penum"
	"github.com/vertesan/solis-server/internal/proto/ptransaction"
	"github.com/vertesan/solis-server/internal/utils/config"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"google.golang.org/protobuf/proto"
)

type LiveBuddy struct {
	LenderLogin     int64
	Owner           string
	Position        int32
	Card            *ptransaction.UserCard
	Character       *ptransaction.UserCharacter
	Friend, Offered bool
}

func CheckBuddyQuestArea(ctx context.Context, self string, t penum.AreaType) error {
	feature := penum.FunctionLockType_FunctionLockType_BuddyUse
	switch t {
	case penum.AreaType_AreaType_Contest:
		feature = penum.FunctionLockType_FunctionLockType_BuddyUseQuestContest
	case penum.AreaType_AreaType_Main, penum.AreaType_AreaType_Tower, penum.AreaType_AreaType_SubTower, penum.AreaType_AreaType_Unknown:
	default:
		return FailedPreconditionf("this live mode does not allow a borrowed idol")
	}
	return RequireFunctionUnlocked(ctx, self, feature)
}

// The current binding uses transaction.UserDeckPosition; the client also
// defines api.UserDeckPosition, whose field 8 is buddyUserId and 9 is hairId.
// Decode the rental layout using that declaration. Old personal slots send
// their hair ID in field 8; ordinary saved decks never take this path.
func PrepareBuddyFormation(ctx context.Context, self string, saved *LiveFormation, overrides []*ptransaction.UserDeckPosition, name string) (*LiveFormation, error) {
	if len(overrides) == 0 {
		return saved, nil
	}
	if len(overrides) > 5 {
		return nil, InvalidArgumentf("a rental layout has at most five positions")
	}
	result := &LiveFormation{Name: saved.Name}
	if name != "" {
		result.Name = name
	}
	slots := map[int32]*ptransaction.UserDeckPosition{}
	for _, p := range saved.Positions {
		slots[p.Position] = p
	}
	seen := map[int32]bool{}
	for _, raw := range overrides {
		if raw.GetPosition() < 1 || raw.GetPosition() > 5 || raw.GetCardId() == "" || seen[raw.Position] {
			return nil, FailedPreconditionf("invalid rental deck position")
		}
		seen[raw.Position] = true
		bytes, err := proto.Marshal(raw)
		if err != nil {
			return nil, err
		}
		var wire papi.UserDeckPosition
		if err := proto.Unmarshal(bytes, &wire); err != nil {
			return nil, err
		}
		pos := proto.Clone(raw).(*ptransaction.UserDeckPosition)
		pos.ProtoReflect().SetUnknown(nil)
		pos.HairId = wire.HairId
		var public *ptransaction.UserPublic
		if wire.BuddyUserId != "" {
			public, err = opuser.FindSocialPublic(ctx, wire.BuddyUserId)
			if errors.Is(err, mongo.ErrNoDocuments) && wire.HairId == "" {
				if _, hairErr := opuser.FindUserHair(ctx, self, wire.BuddyUserId); hairErr == nil {
					pos.HairId = wire.BuddyUserId
					err = nil
				} else if !errors.Is(hairErr, mongo.ErrNoDocuments) {
					return nil, hairErr
				}
			}
			if errors.Is(err, mongo.ErrNoDocuments) {
				return nil, FailedPreconditionf("buddy is no longer available")
			}
			if err != nil {
				return nil, err
			}
		}
		owner := self
		if public != nil {
			if result.Buddy != nil || public.ServerUserId == self {
				return nil, FailedPreconditionf("choose one other manager's buddy card")
			}
			owner = public.ServerUserId
			lender, err := opuser.FindUser(ctx, owner)
			if err != nil {
				return nil, err
			}
			if lender.BuddyCardId != pos.CardId {
				return nil, FailedPreconditionf("the lender's shared card changed")
			}
			c, err := opuser.FindUserCard(ctx, owner, pos.CardId)
			if err != nil {
				return nil, err
			}
			master, err := opmaster.FindCard(ctx, pos.CardId)
			if err != nil {
				return nil, err
			}
			borrower, err := opuser.FindUser(ctx, self)
			if err != nil {
				return nil, err
			}
			level, err := opmaster.FindManagerLevel(ctx, borrower.ManagerLevel)
			if err != nil {
				return nil, err
			}
			if c.Level > level.MaxCardLevel {
				if err := usercard.ApplySupportLevel(ctx, master, c, level.MaxCardLevel); err != nil {
					return nil, err
				}
			}
			character, err := opuser.FindUserCharacter(ctx, owner, master.CharacterId)
			if err != nil {
				return nil, err
			}
			edge, err := opuser.FindFriendEdge(ctx, self, owner)
			if err != nil {
				return nil, err
			}
			result.Buddy = &LiveBuddy{LenderLogin: lender.LastLoginTime, Owner: owner, Position: pos.Position, Card: c, Character: character, Friend: edge != nil && edge.Accepted, Offered: edge != nil && !edge.Accepted}
		} else if _, err := opuser.FindUserCard(ctx, self, pos.CardId); err != nil {
			return nil, err
		}
		if pos.CostumeId != "" {
			if _, err := opuser.FindUserCostume(ctx, owner, pos.CostumeId); err != nil {
				return nil, err
			}
		}
		if pos.HairId != "" {
			if _, err := opuser.FindUserHair(ctx, owner, pos.HairId); err != nil {
				return nil, err
			}
		}
		slots[pos.Position] = pos
	}
	if result.Buddy == nil {
		return nil, FailedPreconditionf("rental layout does not identify a lender")
	}
	for _, pos := range slots {
		result.Positions = append(result.Positions, pos)
	}
	sort.Slice(result.Positions, func(i, j int) bool { return result.Positions[i].Position < result.Positions[j].Position })
	return result, nil
}

func ConsumeBuddyRental(ctx context.Context, self string, b *LiveBuddy, plays int32, now time.Time, updated *papi.UpdatedData) (*papi.FriendApplyToBuddyInfo, error) {
	if b == nil {
		return nil, nil
	}
	if err := opuser.LockSocialAccounts(ctx, self, b.Owner); err != nil {
		return nil, err
	}
	day := JSTDayNumber(now)
	row, err := opuser.CurrentBuddyRental(ctx, self, day)
	if err != nil {
		return nil, err
	}
	settingID, err := config.GetGameSettingId()
	if err != nil {
		return nil, err
	}
	cfg, err := opmaster.FindSetting(ctx, settingID)
	if err != nil {
		return nil, err
	}
	if plays <= 0 || row.DailyRentalAmount > int64(cfg.BuddyRentalDailyLimit)-int64(plays) {
		return nil, FailedPreconditionf("daily buddy rental limit reached")
	}
	row.DailyRentalAmount += int64(plays)
	if err := opuser.UpsertUserBuddy(ctx, self, row); err != nil {
		return nil, err
	}
	updated.Buddy = row
	if err := opuser.RecordBuddyLender(ctx, b.Owner, self, day, SameJSTDay(b.LenderLogin, now.UnixMilli())); err != nil {
		return nil, err
	}
	return &papi.FriendApplyToBuddyInfo{IsActive: !b.Friend, IsAlreadyOffered: b.Offered}, nil
}
