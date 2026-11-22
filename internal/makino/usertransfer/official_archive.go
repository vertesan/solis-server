package usertransfer

import (
	"errors"

	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/proto/ptransaction"
	"go.yaml.in/yaml/v3"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
)

func WriteOfficialArchive(filename string, force bool, snapshot *OfficialSnapshot) error {
	if snapshot == nil || snapshot.UserPublic == nil || snapshot.UserGet == nil || snapshot.HomeEnter == nil {
		return errors.New("incomplete official snapshot")
	}
	if err := validIdentity(snapshot.UserPublic.PublicUserId, snapshot.UserPublic.ServerUserId); err != nil {
		return err
	}
	for _, message := range []proto.Message{snapshot.UserPublic, snapshot.UserGet, snapshot.HomeEnter} {
		if hasUnknownFields(message.ProtoReflect()) {
			return errors.New("official snapshot contains fields newer than this build; update the protobuf definitions before exporting")
		}
	}
	return writeArchive(filename, force, func(encoder *yaml.Encoder) error {
		header := archiveHeader{FormatVersion: archiveVersion, Source: "official", ExportedAt: snapshot.CapturedAt, PublicUserID: snapshot.UserPublic.PublicUserId, ServerUserID: snapshot.UserPublic.ServerUserId, AppVersion: snapshot.AppVersion, MasterVersion: snapshot.MasterVersion, Platform: snapshot.Platform}
		if err := encoder.Encode(header); err != nil {
			return err
		}
		for _, record := range []struct {
			kind    string
			message proto.Message
		}{{"userPublic", snapshot.UserPublic}, {"homeEnter", snapshot.HomeEnter}, {"userGet", snapshot.UserGet}} {
			if err := writeProtoRecord(encoder, record.kind, record.message); err != nil {
				return err
			}
		}
		return encoder.Encode(archiveRecord{Kind: "end", Documents: 3})
	})
}

func ReadOfficialArchive(filename string) (*OfficialSnapshot, error) {
	file, decoder, header, err := openArchive(filename, "official")
	if err != nil {
		return nil, err
	}
	defer file.Close()
	if len(header.Collections) != 0 {
		return nil, errors.New("official snapshot cannot contain local collections")
	}
	snapshot := &OfficialSnapshot{AppVersion: header.AppVersion, MasterVersion: header.MasterVersion, Platform: header.Platform, CapturedAt: header.ExportedAt, UserPublic: &ptransaction.UserPublic{}, UserGet: &papi.UserGetResponse{}, HomeEnter: &papi.HomeEnterResponse{}}
	seen := map[string]bool{}
	for {
		var record archiveRecord
		if err := decodeRecord(decoder, &record); err != nil {
			return nil, err
		}
		if record.Kind == "end" {
			if len(seen) != 3 || record.Documents != 3 || record.Files != 0 || record.Data.Kind != 0 || record.Collection != "" || record.Content != "" || record.Name != "" || record.SHA256 != "" {
				return nil, errors.New("incomplete official snapshot")
			}
			if err := requireEOF(decoder); err != nil {
				return nil, err
			}
			if snapshot.UserPublic.PublicUserId != header.PublicUserID || snapshot.UserPublic.ServerUserId != header.ServerUserID {
				return nil, errors.New("official snapshot identity differs from header")
			}
			return snapshot, nil
		}
		if seen[record.Kind] || record.Data.Kind == 0 || record.Collection != "" || record.Name != "" || record.Content != "" || record.SHA256 != "" || record.Documents != 0 || record.Files != 0 {
			return nil, errors.New("invalid official snapshot record")
		}
		var target proto.Message
		switch record.Kind {
		case "userPublic":
			target = snapshot.UserPublic
		case "userGet":
			target = snapshot.UserGet
		case "homeEnter":
			target = snapshot.HomeEnter
		default:
			return nil, errors.New("unknown official snapshot record")
		}
		seen[record.Kind] = true
		data, err := nodeJSON(&record.Data)
		if err != nil {
			return nil, err
		}
		if err := protojson.Unmarshal(data, target); err != nil {
			return nil, errors.New("invalid official protobuf JSON (contents withheld)")
		}
	}
}

func hasUnknownFields(message protoreflect.Message) bool {
	if len(message.GetUnknown()) != 0 {
		return true
	}
	found := false
	message.Range(func(field protoreflect.FieldDescriptor, value protoreflect.Value) bool {
		if field.IsMap() {
			if field.MapValue().Kind() == protoreflect.MessageKind {
				value.Map().Range(func(_ protoreflect.MapKey, child protoreflect.Value) bool {
					found = hasUnknownFields(child.Message())
					return !found
				})
			}
		} else if field.Kind() == protoreflect.MessageKind || field.Kind() == protoreflect.GroupKind {
			if field.IsList() {
				for i := 0; i < value.List().Len() && !found; i++ {
					found = hasUnknownFields(value.List().Get(i).Message())
				}
			} else {
				found = hasUnknownFields(value.Message())
			}
		}
		return !found
	})
	return found
}
