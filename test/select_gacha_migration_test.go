package test

import (
	"errors"
	"math"
	"path/filepath"
	"slices"
	"testing"

	"github.com/vertesan/solis-server/internal/db/model/solis/smodel"
	"github.com/vertesan/solis-server/internal/db/store/opmaster"
	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"github.com/vertesan/solis-server/internal/makino/masterdata"
	userlogic "github.com/vertesan/solis-server/internal/makino/user"
	"github.com/vertesan/solis-server/internal/makino/usertransfer"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"google.golang.org/protobuf/proto"
)

func TestSelectGachaAccountMigration(t *testing.T) {
	ctx := t.Context()
	suid, _, _ := socialTestAccount(t)
	a, b := smodel.PermanentSelectSunnyTrinityID, smodel.PermanentSelectTsukiLizNoirID
	pools := map[string][]string{a: {"a1", "a2", "a3", "a4", "a5"}, b: {"b1", "b2", "b3", "b4", "b5"}}
	ex := smodel.PermanentSelectExchangeID
	old := &papi.GachaInfo{Id: smodel.PermanentSelectGachaID, SelectedCardIds: []string{"a1", "a2", "b1", "b2", "b3"}, Exchanges: []*papi.GachaExchangeInfo{
		{Id: ex("a1"), ExchangedCount: 2, ExchangedTime: 150}, {Id: ex("b1"), ExchangedCount: 3, ExchangedTime: 180},
		{Id: ex("b2"), ExchangedCount: 0}, {Id: ex("removed"), ExchangedCount: 9}}}
	if err := opuser.UpsertUserGachaInfo(ctx, suid, old); err != nil {
		t.Fatal(err)
	}
	existing := &papi.GachaInfo{Id: a, SelectedCardIds: pools[a], Exchanges: []*papi.GachaExchangeInfo{{Id: ex("a1"), ExchangedCount: math.MaxInt32, ExchangedTime: 100}}}
	if err := opuser.UpsertUserGachaInfo(ctx, suid, existing); err != nil {
		t.Fatal(err)
	}
	if err := opuser.MigrateSelectGachaAccount(ctx, suid, pools); err == nil {
		t.Fatal("overflowing exchange count committed")
	}
	if _, err := opuser.FindUserGachaInfo(ctx, suid, b); !errors.Is(err, mongo.ErrNoDocuments) {
		t.Fatalf("failed migration left partial group state: %v", err)
	}
	existing.Exchanges[0].ExchangedCount = 4
	if err := opuser.UpsertUserGachaInfo(ctx, suid, existing); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := opuser.MigrateSelectGachaAccount(ctx, suid, pools); err != nil {
			t.Fatal(err)
		}
		gotA, err := opuser.FindUserGachaInfo(ctx, suid, a)
		if err != nil || !slices.Equal(gotA.GetSelectedCardIds(), existing.SelectedCardIds) || len(gotA.GetExchanges()) != 1 || gotA.Exchanges[0].ExchangedCount != 6 || gotA.Exchanges[0].ExchangedTime != 150 {
			t.Fatalf("first group merge: %v, %v", gotA, err)
		}
		gotB, err := opuser.FindUserGachaInfo(ctx, suid, b)
		if err != nil || len(gotB.GetSelectedCardIds()) != 0 || len(gotB.GetExchanges()) != 1 || !proto.Equal(gotB.Exchanges[0], old.Exchanges[1]) {
			t.Fatalf("mixed selection or counters copied incorrectly: %v, %v", gotB, err)
		}
	}
}

func TestNativeSelectGachaMigration(t *testing.T) {
	ctx := t.Context()
	pools, err := opmaster.FindPermanentSelectPools(ctx)
	if err != nil {
		t.Fatal(err)
	}
	const banner = smodel.PermanentSelectSunnyTrinityID
	if len(pools[banner]) < 5 {
		t.Skip("requires the grouped select banner master")
	}
	t.Setenv("SOLIS_RESOURCE_DIR", t.TempDir())
	owner, err := masterdata.AcquireOwnership()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := owner.Close(); err != nil {
			t.Error(err)
		}
	})
	suid, pid, _ := socialTestAccount(t)
	old := &papi.GachaInfo{Id: smodel.PermanentSelectGachaID, SelectedCardIds: pools[banner][:5], Exchanges: []*papi.GachaExchangeInfo{
		{Id: smodel.PermanentSelectExchangeID(pools[banner][0]), ExchangedCount: 2, ExchangedTime: 97}}}
	if err := opuser.UpsertUserGachaInfo(ctx, suid, old); err != nil {
		t.Fatal(err)
	}
	roundtrip := func() {
		t.Helper()
		archive := filepath.Join(t.TempDir(), "user.yaml")
		if _, err := usertransfer.ExportLocal(ctx, pid, "", archive, false); err != nil {
			t.Fatal(err)
		}
		if err := userlogic.DeleteUser(ctx, suid); err != nil {
			t.Fatal(err)
		}
		if _, err := usertransfer.ImportLocal(ctx, archive, false); err != nil {
			t.Fatal(err)
		}
	}
	roundtrip()
	got, err := opuser.FindUserGachaInfo(ctx, suid, banner)
	if err != nil || !slices.Equal(got.GetSelectedCardIds(), old.SelectedCardIds) || len(got.GetExchanges()) != 1 || !proto.Equal(got.Exchanges[0], old.Exchanges[0]) {
		t.Fatalf("old native save did not retain its selection and exchange count: %v, %v", got, err)
	}
	before := backupStorageDigest(t, ctx, suid)
	roundtrip()
	if after := backupStorageDigest(t, ctx, suid); after != before {
		t.Fatal("restoring an already migrated account changed its BSON state")
	}
}
