package masterdata

import (
	"context"
	"errors"
	"math"
	"path/filepath"

	"github.com/google/uuid"
	"github.com/vertesan/solis-server/internal/db/model/master/mname"
	"github.com/vertesan/solis-server/internal/proto/penum"
	"github.com/vertesan/solis-server/internal/proto/pmaster"
	"github.com/vertesan/solis-server/internal/proto/ptransaction"
	"github.com/vertesan/solis-server/internal/utils/config"
	"github.com/vertesan/solis-server/internal/utils/crypto"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// Client 6.1.1 sets the home Roulette button active exactly when function
// lock 36 is unlocked. A missing row is treated as unlocked. Its level check
// precedes evaluating the unlock condition, including custom/shared conditions.
func lockRoulette(message proto.Message) bool {
	row := message.ProtoReflect()
	fields := row.Descriptor().Fields()
	if row.Get(fields.ByName("type")).Enum() != protoreflect.EnumNumber(penum.FunctionLockType_FunctionLockType_Roulette) {
		return false
	}
	row.Set(fields.ByName("requiredManagerLevel"), protoreflect.ValueOfInt32(math.MaxInt32))
	return true
}

func missingRouletteLock() *pmaster.FunctionLock {
	return &pmaster.FunctionLock{Type: penum.FunctionLockType_FunctionLockType_Roulette, RequiredManagerLevel: math.MaxInt32}
}

func stageRouletteLock(ctx context.Context, directory string, source, current *ptransaction.MasterTagPack) (*StagedPack, error) {
	return stageRecords(ctx, directory, current, true, func(visit func(proto.Message) error) error {
		return crypto.IterateMasterDb(ctx, filepath.Join(config.GetDBDir(), source.FileName), source.CryptoKey, source.Type, func(row map[string]any) error {
			data, ok := row["data"].([]byte)
			if !ok {
				return errors.New("invalid FunctionLock payload")
			}
			msg, err := DecodeRecord(source.Type, data)
			if err != nil {
				return err
			}
			return visit(msg)
		})
	})
}

func PrepareRouletteLock(ctx context.Context) (*ImportRequest, error) {
	version, active, err := activeManifest(ctx)
	if err != nil {
		return nil, err
	}
	pack := active[mname.FunctionLock]
	if pack == nil {
		return nil, nil
	}
	closed, err := roulettePackClosed(ctx, filepath.Join(config.GetDBDir(), pack.FileName), pack)
	if err != nil || closed {
		return nil, err
	}
	request := &ImportRequest{ID: uuid.NewString(), ExpectedVersion: version}
	directory, err := newStagingDirectory(request.ID)
	if err != nil {
		return nil, err
	}
	staged, err := stageRouletteLock(ctx, directory, pack, pack)
	if err != nil || staged == nil {
		return nil, errors.Join(err, RemoveStaging(request.ID))
	}
	request.Packs = []StagedPack{*staged}
	return request, nil
}

func roulettePackClosed(ctx context.Context, path string, pack *ptransaction.MasterTagPack) (bool, error) {
	var closed bool
	err := crypto.IterateMasterDb(ctx, path, pack.CryptoKey, pack.Type, func(row map[string]any) error {
		raw, ok := row["data"].([]byte)
		if !ok {
			return errors.New("invalid FunctionLock payload")
		}
		var lock pmaster.FunctionLock
		if err := proto.Unmarshal(raw, &lock); err != nil {
			return err
		}
		if lock.Type == penum.FunctionLockType_FunctionLockType_Roulette {
			closed = lock.RequiredManagerLevel == math.MaxInt32
		}
		return nil
	})
	return closed, err
}

// Verify the invariant even for manifests submitted directly to the admin API.
func checkRoulettePack(ctx context.Context, path string, pack *ptransaction.MasterTagPack) error {
	if pack.Type != mname.FunctionLock {
		return nil
	}
	closed, err := roulettePackClosed(ctx, path, pack)
	if err != nil {
		return err
	}
	if !closed {
		return errors.New("FunctionLock must keep Roulette disabled; prepare the pack using the current Makino")
	}
	return nil
}

// A reset containing a changed, protected FunctionLock uses normal staged
// publication for the whole batch. Unmodified original targets retain their
// exact bytes, names and baseline backups, even for an all-table reset.
func prepareRouletteReset(ctx context.Context, request *ImportRequest, active, original map[string]*ptransaction.MasterTagPack) error {
	source, current := original[mname.FunctionLock], active[mname.FunctionLock]
	if source == nil || current == nil {
		return nil
	}
	// A future official release may itself close Roulette; an exact reset is
	// then preferable because it can restore the official version.
	closed, err := roulettePackClosed(ctx, filepath.Join(config.GetDBDir(), source.FileName), source)
	if err != nil || closed {
		return err
	}
	directory, err := newStagingDirectory(request.ID)
	if err != nil {
		return err
	}
	staged, err := stageRouletteLock(ctx, directory, source, current)
	if err != nil {
		return errors.Join(err, RemoveStaging(request.ID))
	}
	var others []StagedPack
	for _, pack := range request.Packs {
		if pack.Type != mname.FunctionLock {
			others = append(others, pack)
		}
	}
	request.Packs = others
	if staged == nil {
		return RemoveStaging(request.ID)
	}
	for _, pack := range others {
		root := config.GetDBDir()
		file, err := safeFile(root, pack.FileName)
		if err == nil {
			err = errors.Join(copyChecked(root, filepath.Join(".master-staging", request.ID, pack.FileName), file, pack), file.Close())
		}
		if err != nil {
			return errors.Join(err, RemoveStaging(request.ID))
		}
	}
	request.Reset = false
	request.AllowEmpty = true // Other reset targets may legitimately have an empty baseline.
	request.Packs = append(request.Packs, *staged)
	return nil
}
