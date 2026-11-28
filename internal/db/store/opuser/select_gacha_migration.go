package opuser

import (
	"context"
	"errors"
	"math"
	"slices"

	"github.com/vertesan/solis-server/internal/db/internal/depot"
	"github.com/vertesan/solis-server/internal/db/model/solis/smodel"
	"github.com/vertesan/solis-server/internal/db/model/user/uname"
	"github.com/vertesan/solis-server/internal/db/transaction"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"google.golang.org/protobuf/proto"
)

// MigrateSelectGachaAccount claims the combined banner's state exactly once.
// The claim and all grouped counters commit together, including in native imports.
func MigrateSelectGachaAccount(ctx context.Context, suid string, pools map[string][]string) error {
	if len(pools) == 0 {
		return nil
	}
	return transaction.WithTransaction(ctx, func(ctx context.Context) (any, error) {
		var old papi.GachaInfo
		err := depot.User.Collection(uname.UserGachaInfo).FindOneAndUpdate(ctx, bson.M{"SUID": suid, "id": smodel.PermanentSelectGachaID, "selectSplitMigrated": bson.M{"$ne": true}}, bson.M{"$set": bson.M{"selectSplitMigrated": true}}).Decode(&old)
		if errors.Is(err, mongo.ErrNoDocuments) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		for id, cards := range pools {
			if err := carrySelectState(ctx, suid, id, cards, &old); err != nil {
				return nil, err
			}
		}
		return nil, nil
	})
}

func carrySelectState(ctx context.Context, suid, id string, cards []string, old *papi.GachaInfo) error {
	eligible := make(map[string]bool, len(cards))
	for _, c := range cards {
		eligible[smodel.PermanentSelectExchangeID(c)] = true
	}
	// Selections spanning multiple groups need a new five-card choice.
	keepSelection := len(old.SelectedCardIds) == 5
	for _, c := range old.SelectedCardIds {
		if !eligible[smodel.PermanentSelectExchangeID(c)] {
			keepSelection = false
		}
	}
	var earned []*papi.GachaExchangeInfo
	for _, e := range old.Exchanges {
		if e.GetExchangedCount() > 0 && eligible[e.Id] {
			earned = append(earned, e)
		}
	}
	if !keepSelection && len(earned) == 0 {
		return nil
	}
	state, err := FindUserGachaInfo(ctx, suid, id)
	if errors.Is(err, mongo.ErrNoDocuments) {
		state = &papi.GachaInfo{Id: id}
	} else if err != nil {
		return err
	}
	if keepSelection && len(state.SelectedCardIds) == 0 {
		state.SelectedCardIds = slices.Clone(old.SelectedCardIds)
	}
	for _, e := range earned {
		i := slices.IndexFunc(state.Exchanges, func(s *papi.GachaExchangeInfo) bool { return s.GetId() == e.Id })
		if i < 0 {
			state.Exchanges = append(state.Exchanges, proto.Clone(e).(*papi.GachaExchangeInfo))
			continue
		}
		count := int64(state.Exchanges[i].ExchangedCount) + int64(e.ExchangedCount)
		if count > math.MaxInt32 {
			return errors.New("select exchange count overflows")
		}
		state.Exchanges[i].ExchangedCount = int32(count)
		state.Exchanges[i].ExchangedTime = max(state.Exchanges[i].ExchangedTime, e.ExchangedTime)
	}
	return UpsertUserGachaInfo(ctx, suid, state)
}
