// Package usertransfer implements Solis user backups and minimal official snapshots.
package usertransfer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"go.yaml.in/yaml/v3"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

const archiveVersion = 1

type ImportResult struct {
	PublicUserID string   `json:"publicUserId"`
	ServerUserID string   `json:"serverUserId"`
	Password     string   `json:"password,omitempty"`
	Documents    int      `json:"documents"`
	Files        int      `json:"files"`
	Warnings     []string `json:"warnings,omitempty"`
}

type archiveHeader struct {
	FormatVersion int       `yaml:"formatVersion"`
	Source        string    `yaml:"source"`
	ExportedAt    time.Time `yaml:"exportedAt"`
	PublicUserID  string    `yaml:"publicUserId"`
	ServerUserID  string    `yaml:"serverUserId"`
	AppVersion    string    `yaml:"appVersion"`
	MasterVersion string    `yaml:"masterVersion"`
	Platform      string    `yaml:"platform,omitempty"`
	Collections   []string  `yaml:"collections,omitempty"`
}

type archiveRecord struct {
	Kind       string    `yaml:"kind"`
	Collection string    `yaml:"collection,omitempty"`
	Data       yaml.Node `yaml:"data,omitempty"`
	Name       string    `yaml:"name,omitempty"`
	Content    string    `yaml:"content,omitempty"`
	SHA256     string    `yaml:"sha256,omitempty"`
	Documents  int       `yaml:"documents,omitempty"`
	Files      int       `yaml:"files,omitempty"`
}

var publicIDPattern = regexp.MustCompile(`^[A-Z0-9]{8}$`)

func validIdentity(publicID, serverID string) error {
	parsed, err := uuid.Parse(serverID)
	if !publicIDPattern.MatchString(publicID) || err != nil || parsed.String() != serverID {
		return errors.New("user archive requires an eight-character uppercase public ID and canonical server UUID")
	}
	return nil
}

// CheckExportPath runs before any official authentication request.
func CheckExportPath(name string, force bool) error {
	if name == "" || name == "-" {
		return errors.New("user export requires --file; sensitive backups are never printed to stdout")
	}
	info, err := os.Lstat(name)
	if err == nil {
		if !info.Mode().IsRegular() {
			return errors.New("export destination must be a regular file, not a symlink")
		}
		if !force {
			return errors.New("export file already exists; use --force to replace it")
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	parent, err := os.Stat(filepath.Dir(name))
	if err != nil || !parent.IsDir() {
		return errors.New("export parent directory must already exist")
	}
	return nil
}

func writeArchive(name string, force bool, write func(*yaml.Encoder) error) error {
	return writeArchiveFile(name, force, func(file *os.File) error {
		encoder := yaml.NewEncoder(file)
		encoder.SetIndent(2)
		if err := write(encoder); err != nil {
			return err
		}
		return encoder.Close()
	})
}

// CopyArchive publishes a staged input or completed export atomically, with
// the same private permissions and overwrite policy as writing a new archive.
func CopyArchive(ctx context.Context, source, destination string, force bool) error {
	info, err := os.Lstat(source)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("archive must be a regular file")
	}
	input, err := os.Open(source)
	if err != nil {
		return err
	}
	defer input.Close()
	opened, err := input.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return errors.New("archive changed while opening")
	}
	return writeArchiveFile(destination, force, func(file *os.File) error {
		if _, err := io.Copy(file, input); err != nil {
			return err
		}
		return ctx.Err()
	})
}

func writeArchiveFile(name string, force bool, write func(*os.File) error) error {
	if err := CheckExportPath(name, force); err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(name), ".user-export-*")
	if err != nil {
		return err
	}
	defer func() { file.Close(); os.Remove(file.Name()) }()
	if err := write(file); err != nil {
		return err
	}
	if err := file.Sync(); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	if force {
		if err := CheckExportPath(name, true); err != nil {
			return err
		}
		return os.Rename(file.Name(), name)
	}
	// Link is an atomic no-replace publication; a racing file is never lost.
	return os.Link(file.Name(), name)
}

func jsonNode(data []byte) (*yaml.Node, error) {
	var node yaml.Node
	if err := yaml.Unmarshal(data, &node); err != nil {
		return nil, err
	}
	var block func(*yaml.Node)
	block = func(n *yaml.Node) {
		if n.Kind == yaml.MappingNode || n.Kind == yaml.SequenceNode {
			n.Style = 0
		}
		for _, child := range n.Content {
			block(child)
		}
	}
	block(&node)
	if len(node.Content) != 1 {
		return nil, errors.New("empty archive record")
	}
	return node.Content[0], nil
}

// Preserve mapping order (including compound BSON _id values) and numeric text.
// Reject aliases, duplicate keys and YAML-specific scalar coercions.
func nodeJSON(n *yaml.Node) ([]byte, error) {
	var out bytes.Buffer
	var appendNode func(*yaml.Node, int) error
	appendNode = func(n *yaml.Node, depth int) error {
		if n == nil || depth > 100 {
			return errors.New("invalid or excessively nested archive data")
		}
		switch n.Kind {
		case yaml.MappingNode:
			out.WriteByte('{')
			keys := map[string]bool{}
			for i := 0; i < len(n.Content); i += 2 {
				key := n.Content[i]
				if key.Kind != yaml.ScalarNode || key.Tag != "!!str" || keys[key.Value] {
					return errors.New("archive mapping keys must be unique strings")
				}
				keys[key.Value] = true
				if i > 0 {
					out.WriteByte(',')
				}
				value, _ := json.Marshal(key.Value)
				out.Write(value)
				out.WriteByte(':')
				if err := appendNode(n.Content[i+1], depth+1); err != nil {
					return err
				}
			}
			out.WriteByte('}')
		case yaml.SequenceNode:
			out.WriteByte('[')
			for i, child := range n.Content {
				if i > 0 {
					out.WriteByte(',')
				}
				if err := appendNode(child, depth+1); err != nil {
					return err
				}
			}
			out.WriteByte(']')
		case yaml.ScalarNode:
			switch n.Tag {
			case "!!str":
				value, _ := json.Marshal(n.Value)
				out.Write(value)
			case "!!null":
				out.WriteString("null")
			case "!!bool":
				if n.Value != "true" && n.Value != "false" {
					return errors.New("invalid boolean")
				}
				out.WriteString(n.Value)
			case "!!int", "!!float":
				var value json.Number
				if err := json.Unmarshal([]byte(n.Value), &value); err != nil || !json.Valid([]byte(n.Value)) || strings.HasPrefix(n.Value, `"`) {
					return errors.New("archive numbers must use JSON notation")
				}
				out.WriteString(n.Value)
			default:
				return errors.New("unsupported archive scalar tag")
			}
		default:
			return errors.New("archive aliases and empty nodes are not supported")
		}
		return nil
	}
	if err := appendNode(n, 0); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

func writeProtoRecord(encoder *yaml.Encoder, kind string, value proto.Message) error {
	data, err := protojson.Marshal(value)
	if err != nil {
		return err
	}
	node, err := jsonNode(data)
	if err != nil {
		return err
	}
	return encoder.Encode(archiveRecord{Kind: kind, Data: *node})
}

func openArchive(name, source string) (*os.File, *yaml.Decoder, *archiveHeader, error) {
	info, err := os.Lstat(name)
	if err != nil {
		return nil, nil, nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, nil, nil, errors.New("archive must be a regular file, not a symlink")
	}
	file, err := os.Open(name)
	if err != nil {
		return nil, nil, nil, err
	}
	decoder := yaml.NewDecoder(file)
	decoder.KnownFields(true)
	var header archiveHeader
	if err = decoder.Decode(&header); err == nil {
		if header.FormatVersion != archiveVersion || header.Source != source {
			err = errors.New("unsupported user archive format or source; --official must match the archive")
		} else {
			err = validIdentity(header.PublicUserID, header.ServerUserID)
		}
	}
	if err != nil {
		file.Close()
		return nil, nil, nil, errors.New("invalid user archive header (contents withheld)")
	}
	return file, decoder, &header, nil
}

func requireEOF(decoder *yaml.Decoder) error {
	var extra yaml.Node
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return errors.New("unexpected data after archive end")
	}
	return nil
}

func decodeRecord(decoder *yaml.Decoder, record *archiveRecord) error {
	if err := decoder.Decode(record); err != nil {
		if errors.Is(err, io.EOF) {
			return errors.New("user archive is truncated (missing end record)")
		}
		return fmt.Errorf("invalid archive record (%T; contents withheld)", err)
	}
	return nil
}
