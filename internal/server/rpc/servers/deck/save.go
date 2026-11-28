package deck

import (
	"context"
	"math"
	"strings"
	"unicode/utf8"

	"github.com/vertesan/solis-server/internal/db/store/opmaster"
	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"github.com/vertesan/solis-server/internal/db/transaction"
	userdeck "github.com/vertesan/solis-server/internal/makino/user/deck"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/proto/penum"
	"github.com/vertesan/solis-server/internal/proto/ptransaction"
	"github.com/vertesan/solis-server/internal/server/rpc/servers/internal/viber"
	"github.com/vertesan/solis-server/internal/utils/config"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func (s *DeckServer) Save(ctx context.Context, req *papi.DeckSaveRequest) (*papi.DeckSaveResponse, error) {
	if req.GetNumber() < 0 || len(req.GetUserDeckPositions()) > 5 || !utf8.ValidString(req.GetName()) || strings.ContainsRune(req.GetName(), 0) {
		return nil, viber.InvalidArgumentf("invalid deck number, name, or position count")
	}
	if _, ok := penum.DeckEditType_name[int32(req.GetDeckEditType())]; !ok {
		return nil, viber.InvalidArgumentf("invalid deck edit type")
	}
	suid := viber.GetSuid(ctx).String()
	var response *papi.DeckSaveResponse
	err := transaction.WithTransaction(ctx, func(ctx context.Context) (any, error) {
		decks, err := opuser.FindAllUserDecks(ctx, suid)
		if err != nil {
			return nil, err
		}
		var saved *ptransaction.UserDeck
		var highest int64
		for _, deck := range decks {
			highest = max(highest, int64(deck.GetNumber()))
			if deck.GetNumber() == req.GetNumber() {
				saved = deck
			}
		}
		if req.GetNumber() != 0 && saved == nil {
			return nil, status.Error(codes.NotFound, "deck does not exist")
		}
		if req.GetNumber() == 0 {
			settingID, err := config.GetGameSettingId()
			if err != nil {
				return nil, err
			}
			setting, err := opmaster.FindSetting(ctx, settingID)
			if err != nil {
				return nil, err
			}
			if setting.GetDeckCountMax() <= 0 || len(decks) >= int(setting.GetDeckCountMax()) {
				return nil, status.Error(codes.ResourceExhausted, "saved deck limit reached")
			}
		}
		positions, err := viber.ValidateDeckPositions(ctx, suid, req.GetUserDeckPositions())
		if err != nil {
			return nil, err
		}
		updated := &papi.UpdatedData{}
		if saved == nil {
			user, err := opuser.FindUser(ctx, suid)
			if err != nil {
				return nil, err
			}
			sequence := max(user.GetDeckSequence(), highest)
			if sequence < 0 || sequence >= math.MaxInt32 {
				return nil, viber.FailedPreconditionf("deck sequence is exhausted")
			}
			// Repair a stale sequence without ever reusing a saved deck ID.
			if sequence != user.GetDeckSequence() {
				user.DeckSequence = sequence
				if err := opuser.UpsertUser(ctx, suid, user); err != nil {
					return nil, err
				}
			}
			saved, err = userdeck.SpawnUserDeck(ctx, suid, 0, req.GetName())
			if err != nil {
				return nil, err
			}
			updated.User, err = opuser.FindUser(ctx, suid)
			if err != nil {
				return nil, err
			}
		} else {
			saved.Name = req.GetName()
		}
		previous, err := opuser.FindUserDeckPositions(ctx, suid, saved.GetNumber())
		if err != nil {
			return nil, err
		}
		if err := opuser.UpsertUserDeck(ctx, suid, saved); err != nil {
			return nil, err
		}
		// Requests are complete occupied layouts, including explicit equipment
		// removals. Do not merge equipment back from the previous card/position.
		if err := opuser.DeleteUserDeckPositions(ctx, suid, saved.GetNumber()); err != nil {
			return nil, err
		}
		occupied := make(map[int32]bool, len(positions))
		for _, position := range positions {
			position.Number = saved.GetNumber()
			occupied[position.GetPosition()] = true
		}
		if err := opuser.UpsertManyUserDeckPositions(ctx, suid, positions); err != nil {
			return nil, err
		}
		updated.Decks, updated.DeckPositions = []*ptransaction.UserDeck{saved}, positions
		common := viber.NewCommonResponse(updated)
		for _, position := range previous {
			if !occupied[position.GetPosition()] {
				common.DeletedData.DeckPositions = append(common.DeletedData.DeckPositions, &ptransaction.UserDeckPosition{Number: saved.GetNumber(), Position: position.GetPosition()})
			}
		}
		response = &papi.DeckSaveResponse{CommonResponse: common}
		return nil, nil
	})
	return response, viber.GameplayError(err)
}
