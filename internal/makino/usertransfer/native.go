package usertransfer

import (
	"bufio"
	"context"
	"crypto/md5"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/vertesan/solis-server/internal/db/model/solis/smodel"
	"github.com/vertesan/solis-server/internal/db/model/user/umodel"
	"github.com/vertesan/solis-server/internal/db/model/user/uname"
	"github.com/vertesan/solis-server/internal/db/store/opmaster"
	"github.com/vertesan/solis-server/internal/db/store/opsolis"
	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"github.com/vertesan/solis-server/internal/db/transaction"
	userlogic "github.com/vertesan/solis-server/internal/makino/user"
	"github.com/vertesan/solis-server/internal/utils/config"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.yaml.in/yaml/v3"
)

// Files uploaded through the HTTP server are at most 4 MiB. Keep a generous
// bound for legacy files while processing only one image/document at a time.
const maxPhotoArchiveFile = 16 << 20
const maxBSONDocument = 16 << 20

// CheckExportPhotoPath keeps an output archive out of the account's own photos.
func CheckExportPhotoPath(publicID, filename string) error {
	photoPath, err := photoDirectory(publicID, false)
	if err != nil {
		return err
	}
	if source, err := filepath.EvalSymlinks(photoPath); err == nil {
		parent, err := filepath.EvalSymlinks(filepath.Dir(filename))
		if err != nil {
			return err
		}
		source, err = filepath.Abs(source)
		if err != nil {
			return err
		}
		parent, err = filepath.Abs(parent)
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(source, parent)
		if err != nil {
			return err
		}
		if relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
			return errors.New("export file must be outside the user's photo directory")
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	return nil
}

// ExportLocal snapshots account documents and photos while their owner is locked.
func ExportLocal(ctx context.Context, publicID, serverID, filename string, force bool) (*ImportResult, error) {
	if (publicID == "") == (serverID == "") {
		return nil, errors.New("export requires exactly one of --id or --suid")
	}
	if err := CheckExportPath(filename, force); err != nil {
		return nil, err
	}
	auth, release, err := userlogic.LockExistingAccount(ctx, publicID, serverID)
	if err != nil {
		return nil, fmt.Errorf("find export account: %w", err)
	}
	defer release()
	if err = validIdentity(auth.PublicUserId, auth.ServerUserId); err != nil {
		return nil, err
	}
	if err := CheckExportPhotoPath(auth.PublicUserId, filename); err != nil {
		return nil, err
	}
	if err = opuser.CheckUnregisteredUserCollections(ctx, auth.ServerUserId); err != nil {
		return nil, err
	}
	profile, err := opsolis.FindServerProfile(ctx)
	if err != nil {
		return nil, err
	}
	header := archiveHeader{FormatVersion: archiveVersion, Source: "solis", ExportedAt: time.Now().UTC(), PublicUserID: auth.PublicUserId, ServerUserID: auth.ServerUserId, AppVersion: profile.AppVersion, MasterVersion: profile.MasterVersion, Collections: collectionNames()}
	result := &ImportResult{PublicUserID: auth.PublicUserId, ServerUserID: auth.ServerUserId}
	spool, err := os.CreateTemp("", ".user-export-documents-")
	if err != nil {
		return nil, err
	}
	defer func() { spool.Close(); os.Remove(spool.Name()) }()
	images := map[string]string{}
	// Reset the spool on each transaction attempt: retries must not duplicate
	// records in the final archive or repeat external file publication.
	err = transaction.WithTransaction(ctx, func(ctx context.Context) (any, error) {
		if err := spool.Truncate(0); err != nil {
			return nil, err
		}
		if _, err := spool.Seek(0, io.SeekStart); err != nil {
			return nil, err
		}
		clear(images)
		result.Documents = 0
		return nil, opuser.ReadUserDocuments(ctx, auth.ServerUserId, func(collection string, raw bson.Raw) error {
			if err := inspectImageRecord(collection, raw, auth.PublicUserId, images); err != nil {
				return err
			}
			if err := writeSpool(spool, collection, raw); err != nil {
				return err
			}
			result.Documents++
			return nil
		})
	})
	if err != nil {
		return nil, err
	}
	if _, err := spool.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	err = writeArchive(filename, force, func(encoder *yaml.Encoder) error {
		if err := encoder.Encode(header); err != nil {
			return err
		}
		digest := sha256.New()
		reader := bufio.NewReader(spool)
		for i := 0; i < result.Documents; i++ {
			collection, raw, err := readSpool(reader)
			if err != nil {
				return err
			}
			data, err := bson.MarshalExtJSON(raw, true, false)
			if err != nil {
				return err
			}
			node, err := jsonNode(data)
			if err != nil {
				return err
			}
			if err := encoder.Encode(archiveRecord{Kind: "document", Collection: collection, Data: *node}); err != nil {
				return err
			}
			addDigest(digest, collection, raw)
		}
		directory, err := photoDirectory(auth.PublicUserId, false)
		if err != nil {
			return err
		}
		entries, err := os.ReadDir(directory)
		if err != nil && !os.IsNotExist(err) {
			return err
		}
		for _, entry := range entries {
			if err := ctx.Err(); err != nil {
				return err
			}
			if !safePhotoFilename(entry.Name()) || !entry.Type().IsRegular() {
				return errors.New("user photo directory contains a nonregular file or unsupported name")
			}
			data, err := readPhotoFile(filepath.Join(directory, entry.Name()))
			if err != nil {
				return err
			}
			if err := verifyImage(entry.Name(), data, images); err != nil {
				return err
			}
			checksum := sha256.Sum256(data)
			if err := encoder.Encode(archiveRecord{Kind: "file", Name: entry.Name(), Content: base64.StdEncoding.EncodeToString(data), SHA256: hex.EncodeToString(checksum[:])}); err != nil {
				return err
			}
			addDigest(digest, entry.Name(), data)
			result.Files++
		}
		if len(images) != 0 {
			return errors.New("published photo image files are missing; refusing incomplete backup")
		}
		return encoder.Encode(archiveRecord{Kind: "end", Documents: result.Documents, Files: result.Files, SHA256: hex.EncodeToString(digest.Sum(nil))})
	})
	return result, err
}

type preparedNative struct {
	rebuildRankings bool
	migrateSelect   bool
	header          *archiveHeader
	auth            umodel.UserAuth
	stage           string
	spool           string
	photos          string
	result          *ImportResult
}

// ImportLocal validates the complete archive before publishing files or data.
func ImportLocal(ctx context.Context, filename string, dryRun bool) (*ImportResult, error) {
	prepared, err := prepareNative(ctx, filename)
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(prepared.stage)
	release, err := userlogic.LockAccountFiles(ctx, prepared.header.PublicUserID)
	if err != nil {
		return nil, err
	}
	defer release()
	if err = checkNativeDestination(ctx, prepared); err != nil {
		return nil, err
	}
	profile, err := opsolis.FindServerProfile(ctx)
	if err != nil {
		return nil, err
	}
	if profile.MasterVersion != prepared.header.MasterVersion {
		prepared.result.Warnings = append(prepared.result.Warnings, "Archive master version differs from the local version.")
	}
	if dryRun {
		return prepared.result, nil
	}
	target, err := photoDirectory(prepared.header.PublicUserID, true)
	if err != nil {
		return nil, err
	}
	published := false
	readyToCommit := false
	err = transaction.WithTransaction(ctx, func(ctx context.Context) (any, error) {
		// A retried callback means the previous attempt did not commit.
		readyToCommit = false
		if err := checkNativeIdentity(ctx, prepared); err != nil {
			return nil, err
		}
		if err := opuser.CheckUserStorageEmpty(ctx, prepared.header.ServerUserID); err != nil {
			return nil, err
		}
		file, err := os.Open(prepared.spool)
		if err != nil {
			return nil, err
		}
		defer file.Close()
		reader := bufio.NewReader(file)
		for i := 0; i < prepared.result.Documents; i++ {
			collection, raw, err := readSpool(reader)
			if err != nil {
				return nil, err
			}
			if err := opuser.InsertUserDocument(ctx, collection, prepared.header.ServerUserID, raw); err != nil {
				return nil, err
			}
		}
		if prepared.migrateSelect {
			pools, err := opmaster.FindPermanentSelectPools(ctx)
			if err != nil {
				return nil, err
			}
			if err := opuser.MigrateSelectGachaAccount(ctx, prepared.header.ServerUserID, pools); err != nil {
				return nil, err
			}
		}
		if prepared.rebuildRankings {
			if err := opuser.RestoreUserRankings(ctx, prepared.header.ServerUserID); err != nil {
				return nil, err
			}
		}
		// Publish once, after the inserts and uniqueness checks have succeeded,
		// immediately before the account becomes visible to other sessions.
		if prepared.result.Files > 0 && !published {
			if err := os.Rename(prepared.photos, target); err != nil {
				return nil, err
			}
			published = true
		}
		readyToCommit = true
		return nil, nil
	})
	if err != nil && published {
		var serverErr mongo.ServerError
		aborted := errors.As(err, &serverErr) && !serverErr.HasErrorLabel("UnknownTransactionCommitResult") &&
			(serverErr.HasErrorLabel("TransientTransactionError") || mongo.IsDuplicateKeyError(err))
		if !readyToCommit || aborted {
			return nil, errors.Join(err, os.Rename(target, prepared.photos))
		}
		// An uncertain MongoDB commit must never cause deletion of potentially
		// committed image files. Leave exact recovery instructions instead.
		return nil, fmt.Errorf("user import failed or commit is uncertain; photos retained at %q; inspect account state before retrying: %w", target, err)
	}
	return prepared.result, err
}

func prepareNative(ctx context.Context, filename string) (prepared *preparedNative, retErr error) {
	file, decoder, header, err := openArchive(filename, "solis")
	if err != nil {
		return nil, err
	}
	defer file.Close()
	names := collectionNames()
	exported := slices.Clone(header.Collections)
	slices.Sort(exported)
	// Older archives predate competitive seasons. Their absent history is empty.
	legacy := slices.DeleteFunc(slices.Clone(names), func(n string) bool {
		switch n {
		case uname.UserGvgSeason, uname.UserPvpSeason, uname.UserLeagueSeason, uname.UserLeagueDay, uname.UserLeagueReplay, uname.UserLeagueCardStat:
			return true
		}
		return false
	})
	if !slices.Equal(exported, names) && !slices.Equal(exported, legacy) {
		return nil, errors.New("archive collection list does not match this server build")
	}
	// Stage on the resource filesystem so photo publication is one rename.
	directory, err := photoDirectory(header.PublicUserID, true)
	if err != nil {
		return nil, err
	}
	stage, err := os.MkdirTemp(filepath.Dir(directory), ".user-import-")
	if err != nil {
		return nil, err
	}
	defer func() {
		if retErr != nil {
			os.RemoveAll(stage)
		}
	}()
	prepared = &preparedNative{rebuildRankings: slices.Equal(exported, legacy), header: header, stage: stage, spool: filepath.Join(stage, "documents.bson"), photos: filepath.Join(stage, "photos"), result: &ImportResult{PublicUserID: header.PublicUserID, ServerUserID: header.ServerUserID}}
	if err := os.Mkdir(prepared.photos, 0700); err != nil {
		return nil, err
	}
	spool, err := os.OpenFile(prepared.spool, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return nil, err
	}
	defer spool.Close()
	digest := sha256.New()
	seen := map[string]bool{}
	counts := map[string]int{}
	images := map[string]string{}
	filesStarted := false
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		var record archiveRecord
		if err := decodeRecord(decoder, &record); err != nil {
			return nil, err
		}
		switch record.Kind {
		case "document":
			if filesStarted || record.Data.Kind == 0 || record.Name != "" || record.Content != "" || record.SHA256 != "" || record.Files != 0 || record.Documents != 0 {
				return nil, errors.New("invalid document record")
			}
			data, err := nodeJSON(&record.Data)
			if err != nil {
				return nil, err
			}
			var raw bson.Raw
			if err = bson.UnmarshalExtJSON(data, true, &raw); err != nil || len(raw) > maxBSONDocument {
				return nil, errors.New("invalid or oversized BSON document in archive")
			}
			if err = opuser.ValidateUserDocument(record.Collection, header.ServerUserID, raw); err != nil {
				return nil, err
			}
			// Current native backups preserve every BSON value, including derived
			// ranking keys. Older servers and offline pre-migration exports need a backfill.
			switch record.Collection {
			case uname.UserGachaInfo:
				id, _ := raw.Lookup("id").StringValueOK()
				migrated, _ := raw.Lookup("selectSplitMigrated").BooleanOK()
				if id == smodel.PermanentSelectGachaID && !migrated {
					prepared.migrateSelect = true
				}
			case uname.UserHierarchy, uname.UserCompany, uname.UserCharacter:
				if raw.Lookup("rankDivision").Type == 0 || raw.Lookup("rankScore").Type == 0 {
					prepared.rebuildRankings = true
				}
			case uname.UserQuest, uname.UserFanEventRanking:
				if raw.Lookup("rankDivision").Type == 0 {
					prepared.rebuildRankings = true
				}
			}
			id := raw.Lookup("_id")
			if id.Type == 0 {
				return nil, errors.New("native archive document is missing _id")
			}
			key := record.Collection + "\x00" + string([]byte{byte(id.Type)}) + string(id.Value)
			if seen[key] {
				return nil, errors.New("duplicate document ID in user archive")
			}
			seen[key] = true
			counts[record.Collection]++
			if record.Collection == uname.UserAuth {
				if err := bson.Unmarshal(raw, &prepared.auth); err != nil {
					return nil, errors.New("invalid archived user authentication")
				}
				if prepared.auth.PublicUserId != header.PublicUserID || prepared.auth.ServerUserId != header.ServerUserID || prepared.auth.FirebaseId == "" {
					return nil, errors.New("archive authentication identity does not match header")
				}
			}
			if record.Collection == uname.UserPublic {
				puid, ok := raw.Lookup("publicUserId").StringValueOK()
				if !ok || puid != header.PublicUserID {
					return nil, errors.New("archive public identity does not match header")
				}
			}
			if err := inspectImageRecord(record.Collection, raw, header.PublicUserID, images); err != nil {
				return nil, err
			}
			if err := writeSpool(spool, record.Collection, raw); err != nil {
				return nil, err
			}
			addDigest(digest, record.Collection, raw)
			prepared.result.Documents++
		case "file":
			filesStarted = true
			if !safePhotoFilename(record.Name) || record.Data.Kind != 0 || record.Collection != "" || record.Files != 0 || record.Documents != 0 || len(record.Content) > base64.StdEncoding.EncodedLen(maxPhotoArchiveFile) {
				return nil, errors.New("invalid photo file record")
			}
			data, err := base64.StdEncoding.DecodeString(record.Content)
			if err != nil {
				return nil, errors.New("invalid photo file encoding")
			}
			checksum := sha256.Sum256(data)
			if record.SHA256 != hex.EncodeToString(checksum[:]) {
				return nil, errors.New("photo checksum mismatch")
			}
			if err := verifyImage(record.Name, data, images); err != nil {
				return nil, err
			}
			out, err := os.OpenFile(filepath.Join(prepared.photos, record.Name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
			if err != nil {
				return nil, errors.New("duplicate or invalid photo filename")
			}
			_, writeErr := out.Write(data)
			closeErr := out.Close()
			if err := errors.Join(writeErr, closeErr); err != nil {
				return nil, err
			}
			addDigest(digest, record.Name, data)
			prepared.result.Files++
		case "end":
			if record.Data.Kind != 0 || record.Collection != "" || record.Name != "" || record.Content != "" || record.Documents != prepared.result.Documents || record.Files != prepared.result.Files || record.SHA256 != hex.EncodeToString(digest.Sum(nil)) {
				return nil, errors.New("archive totals or checksum mismatch")
			}
			if counts[uname.UserAuth] != 1 || counts[uname.UserPublic] != 1 || counts[uname.User] != 1 {
				return nil, errors.New("archive must contain exactly one user, authentication record and public identity")
			}
			if len(images) != 0 {
				return nil, errors.New("archive is missing published photo files")
			}
			if err := requireEOF(decoder); err != nil {
				return nil, err
			}
			if err := spool.Close(); err != nil {
				return nil, err
			}
			return prepared, nil
		default:
			return nil, errors.New("unknown user archive record kind")
		}
	}
}

func collectionNames() []string {
	var names []string
	for _, c := range opuser.UserCollections() {
		names = append(names, c.Name)
	}
	slices.Sort(names)
	return names
}

func checkNativeIdentity(ctx context.Context, p *preparedNative) error {
	for _, lookup := range []func() (*umodel.UserAuth, error){func() (*umodel.UserAuth, error) { return opuser.GetUserAuthByPublicId(ctx, p.header.PublicUserID) }, func() (*umodel.UserAuth, error) { return opuser.GetUserAuthByServerId(ctx, p.header.ServerUserID) }, func() (*umodel.UserAuth, error) { return opuser.GetUserAuthByFirebaseId(ctx, p.auth.FirebaseId) }} {
		_, err := lookup()
		if err == nil {
			return errors.New("user identity already exists; imports never overwrite accounts")
		}
		if !errors.Is(err, mongo.ErrNoDocuments) {
			return err
		}
	}
	return nil
}

func checkNativeDestination(ctx context.Context, p *preparedNative) error {
	if err := checkNativeIdentity(ctx, p); err != nil {
		return err
	}
	if err := opuser.CheckUnregisteredUserCollections(ctx, p.header.ServerUserID); err != nil {
		return err
	}
	if err := opuser.CheckUserStorageEmpty(ctx, p.header.ServerUserID); err != nil {
		return err
	}
	target, err := photoDirectory(p.header.PublicUserID, false)
	if err != nil {
		return err
	}
	if _, err := os.Lstat(target); err == nil {
		return errors.New("destination photo directory already exists; imports never overwrite files")
	} else if !os.IsNotExist(err) {
		return err
	}
	return nil
}

func photoDirectory(publicID string, create bool) (string, error) {
	if !publicIDPattern.MatchString(publicID) {
		return "", errors.New("invalid photo owner")
	}
	root := config.GetResourceDir()
	info, err := os.Lstat(root)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return "", errors.New("resource directory must exist and must not be a symlink")
	}
	parent := filepath.Join(root, "Photo")
	info, err = os.Lstat(parent)
	if os.IsNotExist(err) && create {
		err = os.Mkdir(parent, 0755)
		if err == nil || os.IsExist(err) {
			info, err = os.Lstat(parent)
		}
	}
	if err != nil && !os.IsNotExist(err) {
		return "", err
	}
	if err == nil && (!info.IsDir() || info.Mode()&os.ModeSymlink != 0) {
		return "", errors.New("Photo must be a regular directory")
	}
	target := filepath.Join(parent, publicID)
	if info, err = os.Lstat(target); err == nil && (!info.IsDir() || info.Mode()&os.ModeSymlink != 0) {
		return "", errors.New("user photo directory must not be a symlink or regular file")
	} else if err != nil && !os.IsNotExist(err) {
		return "", err
	}
	return target, nil
}

func safePhotoFilename(name string) bool {
	return name != "" && name != "." && name != ".." && name == filepath.Base(name) && !strings.ContainsAny(name, "/\\\x00")
}
func readPhotoFile(name string) ([]byte, error) {
	info, err := os.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxPhotoArchiveFile {
		return nil, errors.New("photo file is not regular or exceeds 16 MiB")
	}
	f, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxPhotoArchiveFile+1))
	if len(data) > maxPhotoArchiveFile {
		return nil, errors.New("photo file exceeds 16 MiB")
	}
	return data, err
}
func addDigest(digest hash.Hash, name string, data []byte) {
	digest.Write([]byte(name))
	digest.Write([]byte{0})
	var size [8]byte
	binary.LittleEndian.PutUint64(size[:], uint64(len(data)))
	digest.Write(size[:])
	digest.Write(data)
}

func inspectImageRecord(collection string, raw bson.Raw, publicID string, images map[string]string) error {
	if collection != uname.UserPhotoImageMetadata {
		return nil
	}
	var metadata umodel.UserPhotoImageMetadata
	if err := bson.Unmarshal(raw, &metadata); err != nil {
		return errors.New("invalid photo image metadata")
	}
	name, ok := strings.CutPrefix(metadata.Name, "Photo/"+publicID+"/")
	if !ok || metadata.PublicUserId != publicID || !safePhotoFilename(name) {
		return errors.New("photo metadata belongs to a different user or has an invalid name")
	}
	if metadata.Generation != "" {
		images[name+".jpg"] = metadata.MD5Hash
	}
	return nil
}
func verifyImage(name string, data []byte, images map[string]string) error {
	if expected, ok := images[name]; ok {
		sum := md5.Sum(data)
		if expected != base64.StdEncoding.EncodeToString(sum[:]) {
			return errors.New("photo bytes do not match database metadata")
		}
		delete(images, name)
	}
	return nil
}
func writeSpool(w io.Writer, collection string, raw bson.Raw) error {
	var size [8]byte
	binary.LittleEndian.PutUint32(size[:4], uint32(len(collection)))
	binary.LittleEndian.PutUint32(size[4:], uint32(len(raw)))
	if _, err := w.Write(size[:]); err != nil {
		return err
	}
	if _, err := io.WriteString(w, collection); err != nil {
		return err
	}
	_, err := w.Write(raw)
	return err
}
func readSpool(r io.Reader) (string, bson.Raw, error) {
	var size [8]byte
	if _, err := io.ReadFull(r, size[:]); err != nil {
		return "", nil, err
	}
	n, m := binary.LittleEndian.Uint32(size[:4]), binary.LittleEndian.Uint32(size[4:])
	if n > 1024 || m > maxBSONDocument {
		return "", nil, errors.New("invalid staged document size")
	}
	name := make([]byte, n)
	raw := make(bson.Raw, m)
	if _, err := io.ReadFull(r, name); err != nil {
		return "", nil, err
	}
	_, err := io.ReadFull(r, raw)
	return string(name), raw, err
}
