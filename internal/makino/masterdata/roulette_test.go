package masterdata

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/vertesan/solis-server/internal/db/model/master/mname"
	"github.com/vertesan/solis-server/internal/proto/penum"
	"github.com/vertesan/solis-server/internal/proto/pmaster"
	"github.com/vertesan/solis-server/internal/proto/ptransaction"
	"github.com/vertesan/solis-server/internal/utils/config"
	"github.com/vertesan/solis-server/internal/utils/crypto"
	"google.golang.org/protobuf/proto"
)

func TestRouletteFunctionLockPublication(t *testing.T) {
	t.Setenv("SOLIS_RESOURCE_DIR", t.TempDir())
	root := config.GetDBDir()
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	key := strings.Repeat("3b", 32)
	other := &pmaster.FunctionLock{Type: penum.FunctionLockType_FunctionLockType_Excursion, RequiredManagerLevel: 17, UnlockConditionId: "shared-condition"}
	roulette := &pmaster.FunctionLock{Type: penum.FunctionLockType_FunctionLockType_Roulette, RequiredManagerLevel: 1, UnlockConditionId: "shared-condition"}
	makePack := func(name string, rows ...*pmaster.FunctionLock) *ptransaction.MasterTagPack {
		t.Helper()
		uri := url.URL{Scheme: "file", Path: filepath.Join(root, name)}
		uri.RawQuery = url.Values{"_pragma_key": {"x'" + key + "'"}}.Encode()
		db, err := sql.Open("sqlite3", uri.String())
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		if _, err := db.Exec("CREATE TABLE FunctionLock (Type INTEGER PRIMARY KEY, data BLOB NOT NULL)"); err != nil {
			t.Fatal(err)
		}
		for _, row := range rows {
			data, err := proto.Marshal(row)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec("INSERT INTO FunctionLock VALUES (?,?)", int32(row.Type), data); err != nil {
				t.Fatal(err)
			}
		}
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(uri.Path)
		if err != nil {
			t.Fatal(err)
		}
		return &ptransaction.MasterTagPack{Type: mname.FunctionLock, FileName: name, CryptoKey: key, FileSize: int32(info.Size())}
	}
	original := makePack(strings.Repeat("a", 64), other, roulette)
	changedOther := proto.Clone(other).(*pmaster.FunctionLock)
	changedOther.RequiredManagerLevel = 22
	// An imported pack can omit the roulette row entirely.
	current := makePack(strings.Repeat("b", 64), changedOther)
	ctx := t.Context()
	if err := checkRoulettePack(ctx, filepath.Join(root, original.FileName), original); err == nil {
		t.Fatal("accepted active official lock as an already protected pack")
	}
	if err := checkRoulettePack(ctx, filepath.Join(root, current.FileName), current); err == nil {
		t.Fatal("missing Roulette lock was treated as disabled")
	}

	// Stage a custom import: enforce the omitted row, retain the user's edit,
	// and demonstrate that importing an explicit unlock is normalized as well.
	for _, include := range []bool{false, true} {
		directory := t.TempDir()
		pack, err := stageRecords(ctx, directory, current, false, func(visit func(proto.Message) error) error {
			if err := visit(proto.Clone(changedOther)); err != nil {
				return err
			}
			if include {
				raw, err := proto.Marshal(roulette)
				if err != nil {
					return err
				}
				dynamic, err := DecodeRecord(mname.FunctionLock, raw)
				if err != nil {
					return err
				}
				return visit(dynamic)
			}
			return nil
		})
		if err != nil || pack == nil {
			t.Fatalf("stage imported locks: %v", err)
		}
		out := filepath.Join(directory, pack.FileName)
		if err := checkRoulettePack(ctx, out, current); err != nil {
			t.Fatal(err)
		}
		locks := testLockRows(t, ctx, out, key)
		got := locks[roulette.Type]
		if len(locks) != 2 || got.GetRequiredManagerLevel() != math.MaxInt32 || !proto.Equal(changedOther, locks[other.Type]) || (include && got.GetUnlockConditionId() != roulette.UnlockConditionId) {
			t.Fatal("selective import lost an unrelated lock or custom condition")
		}
	}
	// Include FunctionLock when resetting all, even if its file was initially
	// identical to the official baseline and thus absent from request.Packs.
	unrelated := fmt.Sprintf("%x", sha256.Sum256([]byte("original")))
	if err := os.WriteFile(filepath.Join(root, unrelated), []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	mixed := &ImportRequest{ID: uuid.NewString(), Reset: true, Packs: []StagedPack{{Type: "Card", BaseFileName: strings.Repeat("d", 64), FileName: unrelated, FileSize: int64(len("original"))}}}
	official := map[string]*ptransaction.MasterTagPack{mname.FunctionLock: original}
	if err := prepareRouletteReset(ctx, mixed, official, official); err != nil {
		t.Fatal(err)
	}
	if mixed.Reset || !mixed.AllowEmpty || len(mixed.Packs) != 2 || mixed.Packs[0].FileName != unrelated || mixed.Packs[1].Type != mname.FunctionLock {
		t.Fatal("mixed reset omitted a baseline or the closed Roulette lock")
	}
	copied, err := StagedPath(root, mixed.ID, unrelated)
	if err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(copied); err != nil || string(data) != "original" {
		t.Fatal("mixed reset did not stage the exact unrelated baseline")
	}
	if err := os.WriteFile(copied, []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(root, unrelated)); err != nil || string(data) != "original" {
		t.Fatal("staging modified the official baseline")
	}
	if err := RemoveStaging(mixed.ID); err != nil {
		t.Fatal(err)
	}
	// A reset recovers the original values on other features and the named
	// condition without modifying the original encrypted file.
	req := &ImportRequest{ID: uuid.NewString(), Reset: true, Packs: []StagedPack{{Type: mname.FunctionLock, FileName: original.FileName, BaseFileName: current.FileName}}}
	active := map[string]*ptransaction.MasterTagPack{mname.FunctionLock: current}
	baseline := map[string]*ptransaction.MasterTagPack{mname.FunctionLock: original}
	if err := prepareRouletteReset(ctx, req, active, baseline); err != nil {
		t.Fatal(err)
	}
	if req.Reset || len(req.Packs) != 1 || req.Packs[0].FileName == original.FileName {
		t.Fatal("protected reset was not staged as a single effective publication")
	}
	staged, err := StagedPath(root, req.ID, req.Packs[0].FileName)
	if err != nil {
		t.Fatal(err)
	}
	locks := testLockRows(t, ctx, staged, key)
	if !proto.Equal(other, locks[other.Type]) || locks[roulette.Type].GetRequiredManagerLevel() != math.MaxInt32 || locks[roulette.Type].GetUnlockConditionId() != "shared-condition" {
		t.Fatal("reset did not preserve the unrelated row or restore the custom condition")
	}
	if !proto.Equal(testLockRows(t, ctx, filepath.Join(root, original.FileName), key)[roulette.Type], roulette) {
		t.Fatal("reset modified official baseline")
	}
	// Simulate publication by installing the content-addressed staged pack.
	if err := os.Rename(staged, filepath.Join(root, req.Packs[0].FileName)); err != nil {
		t.Fatal(err)
	}
	active[mname.FunctionLock] = &ptransaction.MasterTagPack{Type: mname.FunctionLock, FileName: req.Packs[0].FileName, CryptoKey: key}
	repeat := &ImportRequest{ID: uuid.NewString(), Reset: true, Packs: []StagedPack{{Type: mname.FunctionLock, FileName: original.FileName, BaseFileName: req.Packs[0].FileName}}}
	if err := prepareRouletteReset(ctx, repeat, active, baseline); err != nil || len(repeat.Packs) != 0 {
		t.Fatalf("unchanged protected reset generated another version: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, ".master-staging", repeat.ID)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("unchanged reset left staging")
	}
}
func testLockRows(t *testing.T, ctx context.Context, path, key string) map[penum.FunctionLockType]*pmaster.FunctionLock {
	t.Helper()
	locks := map[penum.FunctionLockType]*pmaster.FunctionLock{}
	if err := crypto.IterateMasterDb(ctx, path, key, mname.FunctionLock, func(row map[string]any) error {
		lock := new(pmaster.FunctionLock)
		if err := proto.Unmarshal(row["data"].([]byte), lock); err != nil {
			return err
		}
		locks[lock.Type] = lock
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return locks
}
