package usertransfer

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"github.com/google/uuid"
	"github.com/vertesan/solis-server/internal/utils/config"
)

// Operation uses the same archive rules in the server and the offline CLI.
type Operation struct {
	Command      string `json:"command"`
	Official     bool   `json:"official,omitempty"`
	PublicUserID string `json:"publicUserId,omitempty"`
	ServerUserID string `json:"serverUserId,omitempty"`
	Password     string `json:"password,omitempty"`
	DryRun       bool   `json:"dryRun,omitempty"`
}

func (op Operation) Run(ctx context.Context, filename string, force bool) (*ImportResult, error) {
	switch op.Command {
	case "export":
		if op.Official || op.DryRun || op.Password != "" {
			return nil, errors.New("local export requires a Solis account selector")
		}
		return ExportLocal(ctx, op.PublicUserID, op.ServerUserID, filename, force)
	case "import":
		if op.Official {
			snapshot, err := ReadOfficialArchive(filename)
			if err != nil {
				return nil, err
			}
			return ImportOfficial(ctx, snapshot, OfficialImportOptions{
				PublicUserID: op.PublicUserID, ServerUserID: op.ServerUserID, Password: op.Password, DryRun: op.DryRun,
			})
		}
		if op.PublicUserID != "" || op.ServerUserID != "" || op.Password != "" {
			return nil, errors.New("native archives restore their original identity and credentials")
		}
		return ImportLocal(ctx, filename, op.DryRun)
	default:
		return nil, errors.New("unknown user transfer command")
	}
}

// The CLI and server share this private directory. The HTTP request contains
// its random ID, so archive bytes and caller-supplied paths stay off the API.
func NewArchiveStage() (id, filename string, err error) {
	id = uuid.NewString()
	directory := filepath.Join(config.GetDBDir(), ".user-transfer-"+id)
	if err := os.Mkdir(directory, 0700); err != nil {
		return "", "", err
	}
	return id, filepath.Join(directory, "archive.yaml"), nil
}

func StagedArchivePath(id string) (string, error) {
	parsed, err := uuid.Parse(id)
	if err != nil || parsed.String() != id {
		return "", errors.New("invalid user transfer ID")
	}
	directory := filepath.Join(config.GetDBDir(), ".user-transfer-"+id)
	info, err := os.Lstat(directory)
	if err != nil || !info.IsDir() {
		return "", errors.New("user transfer staging directory unavailable; use the server's resource directory")
	}
	return filepath.Join(directory, "archive.yaml"), nil
}
