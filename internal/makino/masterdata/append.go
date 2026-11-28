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

// PrepareMasterRows stages targeted changes for online or offline publication.
// Each encrypted table is streamed; unrelated rows and customizations survive.
func PrepareMasterRows(ctx context.Context, changes map[string][]IdentifiedMasterRow, removals map[string][]string) (*ImportRequest, error) {
	version, packs, err := activeManifest(ctx)
	if err != nil {
		return nil, err
	}
	request := ImportRequest{ID: uuid.NewString(), ExpectedVersion: version}
	directory, err := newStagingDirectory(request.ID)
	if err != nil {
		return nil, err
	}
	// Once submitted, the publication job owns staging and its recovery.
	tables := make(map[string]bool, len(changes)+len(removals))
	for name := range changes {
		tables[name] = true
	}
	for name, ids := range removals {
		if len(ids) > 0 {
			tables[name] = true
		}
	}
	for _, name := range slices.Sorted(maps.Keys(tables)) {
		pack := packs[name]
		if pack == nil {
			return nil, errors.Join(fmt.Errorf("no active %s master pack", name), RemoveStaging(request.ID))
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
			for _, id := range removals[name] {
				if id == "" {
					return fmt.Errorf("empty %s removal ID", name)
				}
				ids[id] = true
			}
			return crypto.IterateMasterDb(ctx, source, pack.CryptoKey, name, func(row map[string]any) error {
				if id, ok := row["Id"].(string); ok && ids[id] {
					return nil
				}
				return insert(row)
			})
		})
		if err != nil {
			return nil, errors.Join(err, RemoveStaging(request.ID))
		}
		staged, err := finishStagedPack(ctx, directory, target, pack)
		if err != nil {
			return nil, errors.Join(err, RemoveStaging(request.ID))
		}
		request.Packs = append(request.Packs, *staged)
	}
	return &request, nil
}
