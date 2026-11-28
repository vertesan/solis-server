package masterdata

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"

	"github.com/google/uuid"
	"github.com/vertesan/solis-server/internal/utils/config"
	"github.com/vertesan/solis-server/internal/utils/crypto"
	"google.golang.org/protobuf/proto"
)

type IdentifiedMasterRow interface {
	proto.Message
	GetId() string
}

// UpsertMasterRows publishes startup migrations for master tables keyed by Id.
// Stream unrelated encrypted rows unchanged, including local customizations.
func (owner *Ownership) UpsertMasterRows(ctx context.Context, changes map[string][]IdentifiedMasterRow) error {
	version, packs, err := activeManifest(ctx)
	if err != nil {
		return err
	}
	request := ImportRequest{ID: uuid.NewString(), ExpectedVersion: version}
	directory, err := newStagingDirectory(request.ID)
	if err != nil {
		return err
	}
	// Once submitted, the publication job owns staging and its recovery.
	for _, name := range slices.Sorted(maps.Keys(changes)) {
		pack := packs[name]
		if pack == nil {
			return errors.Join(fmt.Errorf("no active %s master pack", name), RemoveStaging(request.ID))
		}
		source := filepath.Join(config.GetDBDir(), pack.FileName)
		target := filepath.Join(directory, name+".building")
		err := crypto.BuildMasterDb(ctx, source, target, pack.CryptoKey, name, func(insert func(map[string]any) error) error {
			schema, err := crypto.InspectMasterDb(ctx, source, pack.CryptoKey, name)
			if err != nil {
				return err
			}
			ids := make(map[string]bool, len(changes[name]))
			for _, message := range changes[name] {
				if string(message.ProtoReflect().Descriptor().Name()) != name || message.GetId() == "" || ids[message.GetId()] {
					return fmt.Errorf("invalid or duplicate %s migration row %q", name, message.GetId())
				}
				row, err := ProjectRecord(schema, message)
				if err != nil {
					return err
				}
				if row["Id"] != message.GetId() {
					return fmt.Errorf("%s migration requires a string Id column", name)
				}
				ids[message.GetId()] = true
				if err := insert(row); err != nil {
					return err
				}
			}
			return crypto.IterateMasterDb(ctx, source, pack.CryptoKey, name, func(row map[string]any) error {
				if id, ok := row["Id"].(string); ok && ids[id] {
					return nil
				}
				return insert(row)
			})
		})
		if err != nil {
			return errors.Join(err, RemoveStaging(request.ID))
		}
		staged, err := finishStagedPack(ctx, directory, target, pack)
		if err != nil {
			return errors.Join(err, RemoveStaging(request.ID))
		}
		request.Packs = append(request.Packs, *staged)
	}
	_, err = owner.Publish(ctx, request)
	return err
}
