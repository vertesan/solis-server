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

// AppendMasterRows publishes startup seeds through the same versioned, crash-
// recoverable transaction as a master import. Existing encrypted-pack rows
// are streamed unchanged into the replacement, including local customizations.
func (owner *Ownership) AppendMasterRows(ctx context.Context, additions map[string][]proto.Message) error {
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
	for _, name := range slices.Sorted(maps.Keys(additions)) {
		pack := packs[name]
		if pack == nil {
			return errors.Join(fmt.Errorf("no active %s master pack", name), RemoveStaging(request.ID))
		}
		source := filepath.Join(config.GetDBDir(), pack.FileName)
		target := filepath.Join(directory, name+".building")
		err := crypto.BuildMasterDb(ctx, source, target, pack.CryptoKey, name, func(insert func(map[string]any) error) error {
			if err := crypto.IterateMasterDb(ctx, source, pack.CryptoKey, name, insert); err != nil {
				return err
			}
			schema, err := crypto.InspectMasterDb(ctx, source, pack.CryptoKey, name)
			if err != nil {
				return err
			}
			for _, message := range additions[name] {
				if string(message.ProtoReflect().Descriptor().Name()) != name {
					return fmt.Errorf("wrong master message type for %s", name)
				}
				row, err := ProjectRecord(schema, message)
				if err != nil {
					return err
				}
				if err := insert(row); err != nil {
					return err
				}
			}
			return nil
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
