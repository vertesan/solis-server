package test

import (
	"bytes"
	"context"
	"crypto/md5"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vertesan/solis-server/internal/db/model/user/umodel"
	"github.com/vertesan/solis-server/internal/db/model/user/uname"
	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"github.com/vertesan/solis-server/internal/db/transaction"
	"github.com/vertesan/solis-server/internal/makino/masterdata"
	userlogic "github.com/vertesan/solis-server/internal/makino/user"
	"github.com/vertesan/solis-server/internal/makino/usertransfer"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.yaml.in/yaml/v3"
)

func TestNativeUserArchiveScenario(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	resource := t.TempDir()
	t.Setenv("SOLIS_RESOURCE_DIR", resource)
	owner, err := masterdata.AcquireOwnership()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = owner.Close() })
	type savedDocument struct {
		collection string
		raw        bson.Raw
	}
	var previous []savedDocument
	if err := opuser.ReadUserDocuments(ctx, testConfig.TestUserSuid, func(collection string, raw bson.Raw) error {
		previous = append(previous, savedDocument{collection, raw})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		restoreCtx, stop := context.WithTimeout(context.Background(), 30*time.Second)
		defer stop()
		if err := transaction.WithTransaction(restoreCtx, func(ctx context.Context) (any, error) {
			if err := opuser.DeleteAllUserData(ctx, testConfig.TestUserSuid); err != nil {
				return nil, err
			}
			for _, document := range previous {
				if err := opuser.InsertUserDocument(ctx, document.collection, testConfig.TestUserSuid, document.raw); err != nil {
					return nil, err
				}
			}
			return nil, nil
		}); err != nil {
			t.Errorf("restore configured account after archive test: %v", err)
		}
	})
	clear := func() {
		t.Helper()
		if err := transaction.WithTransaction(ctx, func(ctx context.Context) (any, error) {
			return nil, opuser.DeleteAllUserData(ctx, testConfig.TestUserSuid)
		}); err != nil {
			t.Fatal(err)
		}
	}
	clear()
	if err := userlogic.CreateUser(ctx, testConfig.TestUserPublicId, testConfig.TestUserSuid, testConfig.TestUserPass); err != nil {
		t.Fatal(err)
	}
	photoDir := filepath.Join(resource, "Photo", testConfig.TestUserPublicId)
	if err := os.MkdirAll(photoDir, 0700); err != nil {
		t.Fatal(err)
	}
	photos := map[string][]byte{"archive-photo": archiveTestJPEG(t, 3), "archive-photo_t": archiveTestJPEG(t, 1)}
	for name, data := range photos {
		writeArchiveTestPhoto(t, photoDir, name, data)
	}
	fixture := backupTestBSON(t, bson.D{
		{Key: "_id", Value: bson.D{{Key: "owner", Value: testConfig.TestUserSuid}, {Key: "fixture", Value: "native-archive"}}},
		{Key: "SUID", Value: testConfig.TestUserSuid},
		{Key: "maximum", Value: int64(math.MaxInt64)},
		{Key: "minimum", Value: int64(math.MinInt64)},
		{Key: "narrow", Value: int32(123)},
		{Key: "binary", Value: bson.Binary{Subtype: 0x80, Data: []byte{0, 1, 255}}},
		{Key: "timestamp", Value: bson.Timestamp{T: 123, I: 456}},
	})
	if err := opuser.InsertUserDocument(ctx, uname.UserAppRequest, testConfig.TestUserSuid, fixture); err != nil {
		t.Fatal(err)
	}
	wantDigest := backupStorageDigest(t, ctx, testConfig.TestUserSuid)
	archive := filepath.Join(t.TempDir(), "user.yaml")
	t.Run("in-flight photo operation", func(t *testing.T) {
		release, err := userlogic.LockAccountFiles(ctx, testConfig.TestUserPublicId)
		if err != nil {
			t.Fatal(err)
		}
		defer release()
		otherCtx, stop := context.WithTimeout(ctx, time.Second)
		defer stop()
		other, err := userlogic.LockAccountFiles(otherCtx, "OTHER001")
		if err != nil {
			t.Fatalf("unrelated account was blocked: %v", err)
		}
		other()
		waitCtx, stop := context.WithTimeout(ctx, 50*time.Millisecond)
		defer stop()
		if _, err := usertransfer.ExportLocal(waitCtx, testConfig.TestUserPublicId, "", archive, false); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("export did not wait for the photo operation: %v", err)
		}
		if _, err := os.Stat(archive); !os.IsNotExist(err) {
			t.Fatal("canceled export published an archive")
		}
	})
	if _, err := usertransfer.ExportLocal(ctx, testConfig.TestUserPublicId, "", filepath.Join(photoDir, "backup.yaml"), false); err == nil {
		t.Fatal("export attempted to include its own output in the photo directory")
	}
	result, err := usertransfer.ExportLocal(ctx, testConfig.TestUserPublicId, "", archive, false)
	if err != nil {
		t.Fatal(err)
	}
	if result.Files != len(photos) || result.Documents < 3 || result.PublicUserID != testConfig.TestUserPublicId || result.ServerUserID != testConfig.TestUserSuid {
		t.Fatalf("incomplete export summary: %+v", result)
	}
	info, err := os.Stat(archive)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("archive permissions are not private: %v %v", info, err)
	}
	originalBytes, err := os.ReadFile(archive)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := usertransfer.ExportLocal(ctx, "", testConfig.TestUserSuid, archive, false); err == nil {
		t.Fatal("export overwrote an existing file without --force")
	}
	if after, err := os.ReadFile(archive); err != nil || !bytes.Equal(after, originalBytes) {
		t.Fatal("rejected export changed existing backup")
	}
	if _, err := usertransfer.ExportLocal(ctx, "", testConfig.TestUserSuid, archive, true); err != nil {
		t.Fatalf("forced export failed: %v", err)
	}
	archiveLink := filepath.Join(filepath.Dir(archive), "link.yaml")
	if err := os.Symlink(archive, archiveLink); err != nil {
		t.Fatal(err)
	}
	if _, err := usertransfer.ExportLocal(ctx, "", testConfig.TestUserSuid, archiveLink, true); err == nil {
		t.Fatal("forced export followed a destination symlink")
	}
	if _, err := usertransfer.ImportLocal(ctx, archiveLink, false); err == nil {
		t.Fatal("import followed an archive symlink")
	}
	if _, err := usertransfer.ImportLocal(ctx, archive, false); err == nil {
		t.Fatal("import overwrote an existing account")
	}
	if got := backupStorageDigest(t, ctx, testConfig.TestUserSuid); got != wantDigest {
		t.Fatal("rejected import changed the existing account")
	}
	clear()
	if err := os.Rename(photoDir, filepath.Join(resource, "original-photos")); err != nil {
		t.Fatal(err)
	}
	assertAbsent := func(t *testing.T) {
		t.Helper()
		if _, err := opuser.GetUserAuthByServerId(ctx, testConfig.TestUserSuid); !errors.Is(err, mongo.ErrNoDocuments) {
			t.Fatalf("invalid/dry-run import changed account state: %v", err)
		}
		if err := opuser.CheckUserStorageEmpty(ctx, testConfig.TestUserSuid); err != nil {
			t.Fatalf("invalid/dry-run import left records behind: %v", err)
		}
		if _, err := os.Lstat(photoDir); !os.IsNotExist(err) {
			t.Fatalf("invalid/dry-run import published photo files: %v", err)
		}
		entries, err := os.ReadDir(filepath.Dir(photoDir))
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range entries {
			if strings.HasPrefix(entry.Name(), ".user-import-") {
				t.Fatal("invalid/dry-run import leaked staging files")
			}
		}
	}
	cases := []struct {
		name, want string
		mutate     func([]*yaml.Node) []*yaml.Node
	}{
		{name: "truncated", want: "truncated", mutate: func(nodes []*yaml.Node) []*yaml.Node { return nodes[:len(nodes)-1] }},
		{name: "wrong owner", want: "ownership", mutate: func(nodes []*yaml.Node) []*yaml.Node {
			record := archiveTestRecord(t, nodes, "document", uname.UserAppRequest)
			archiveTestField(t, archiveTestField(t, record, "data"), "SUID").Value = "not-the-configured-user"
			return nodes
		}},
		{name: "unknown collection", want: "unregistered", mutate: func(nodes []*yaml.Node) []*yaml.Node {
			archiveTestField(t, archiveTestRecord(t, nodes, "document", uname.UserAppRequest), "collection").Value = "unregistered-user-data"
			return nodes
		}},
		{name: "unsafe image path", want: "invalid photo file", mutate: func(nodes []*yaml.Node) []*yaml.Node {
			archiveTestField(t, archiveTestRecord(t, nodes, "file", ""), "name").Value = "../../outside.jpg"
			return nodes
		}},
		{name: "image checksum", want: "checksum", mutate: func(nodes []*yaml.Node) []*yaml.Node {
			archiveTestField(t, archiveTestRecord(t, nodes, "file", ""), "sha256").Value = strings.Repeat("0", 64)
			return nodes
		}},
		{name: "image metadata checksum", want: "metadata", mutate: func(nodes []*yaml.Node) []*yaml.Node {
			record := archiveTestRecord(t, nodes, "file", "")
			data := []byte("different image contents")
			digest := sha256.Sum256(data)
			archiveTestField(t, record, "content").Value = base64.StdEncoding.EncodeToString(data)
			archiveTestField(t, record, "sha256").Value = hex.EncodeToString(digest[:])
			return nodes
		}},
		{name: "archive checksum", want: "checksum", mutate: func(nodes []*yaml.Node) []*yaml.Node {
			archiveTestField(t, archiveTestRecord(t, nodes, "end", ""), "sha256").Value = strings.Repeat("0", 64)
			return nodes
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			nodes := tc.mutate(readArchiveTestNodes(t, archive))
			invalid := filepath.Join(t.TempDir(), "invalid.yaml")
			writeArchiveTestNodes(t, invalid, nodes)
			if _, err := usertransfer.ImportLocal(ctx, invalid, false); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("invalid archive was not rejected for %q: %v", tc.want, err)
			}
			assertAbsent(t)
		})
	}
	if _, err := usertransfer.ImportLocal(ctx, archive, true); err != nil {
		t.Fatalf("valid dry-run failed: %v", err)
	}
	assertAbsent(t)
	if err := os.Mkdir(photoDir, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := usertransfer.ImportLocal(ctx, archive, false); err == nil {
		t.Fatal("import replaced an existing photo directory")
	}
	if err := os.Remove(photoDir); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(resource, "original-photos"), photoDir); err != nil {
		t.Fatal(err)
	}
	if _, err := usertransfer.ImportLocal(ctx, archive, false); err == nil {
		t.Fatal("import followed a destination photo symlink")
	}
	if err := os.Remove(photoDir); err != nil {
		t.Fatal(err)
	}
	assertAbsent(t)
	restored, err := usertransfer.ImportLocal(ctx, archive, false)
	if err != nil {
		t.Fatalf("roundtrip import failed: %v", err)
	}
	if restored.Documents != result.Documents || restored.Files != result.Files || restored.ServerUserID != testConfig.TestUserSuid || restored.PublicUserID != testConfig.TestUserPublicId {
		t.Fatalf("roundtrip counts/identity changed: %+v", restored)
	}
	if got := backupStorageDigest(t, ctx, testConfig.TestUserSuid); got != wantDigest {
		t.Fatal("roundtrip changed BSON content, IDs, numeric widths, or binary subtype")
	}
	for name, expected := range photos {
		data, err := os.ReadFile(filepath.Join(photoDir, name+".jpg"))
		if err != nil || !bytes.Equal(data, expected) {
			t.Fatalf("roundtrip changed photo %q: %v", name, err)
		}
	}
}

func writeArchiveTestPhoto(t *testing.T, dir, name string, data []byte) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name+".jpg"), data, 0600); err != nil {
		t.Fatal(err)
	}
	digest := md5.Sum(data)
	path := "Photo/" + testConfig.TestUserPublicId + "/" + name
	metadata := umodel.UserPhotoImageMetadata{
		ID: path, Name: path, SUID: testConfig.TestUserSuid, PublicUserId: testConfig.TestUserPublicId,
		UploadState: umodel.UserPhotoImageUploadFinalized, Generation: "1234567890000000",
		ContentType: "image/jpeg", MD5Hash: base64.StdEncoding.EncodeToString(digest[:]),
	}
	raw, err := bson.Marshal(metadata)
	if err != nil {
		t.Fatal(err)
	}
	if err := opuser.InsertUserDocument(t.Context(), uname.UserPhotoImageMetadata, testConfig.TestUserSuid, bson.Raw(raw)); err != nil {
		t.Fatal(err)
	}
}

func archiveTestJPEG(t *testing.T, size int) []byte {
	t.Helper()
	value := image.NewRGBA(image.Rect(0, 0, size, size))
	value.Set(0, 0, color.RGBA{R: 225, G: 87, B: 20, A: 255})
	var buffer bytes.Buffer
	if err := jpeg.Encode(&buffer, value, nil); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

func readArchiveTestNodes(t *testing.T, name string) []*yaml.Node {
	t.Helper()
	file, err := os.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	decoder := yaml.NewDecoder(file)
	var nodes []*yaml.Node
	for {
		var node yaml.Node
		if err := decoder.Decode(&node); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			t.Fatal(err)
		}
		nodes = append(nodes, &node)
	}
	return nodes
}

func writeArchiveTestNodes(t *testing.T, name string, nodes []*yaml.Node) {
	t.Helper()
	file, err := os.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	encoder := yaml.NewEncoder(file)
	for _, node := range nodes {
		if err := encoder.Encode(node); err != nil {
			t.Fatal(err)
		}
	}
	if err := encoder.Close(); err != nil {
		t.Fatal(err)
	}
}

func archiveTestField(t *testing.T, node *yaml.Node, key string) *yaml.Node {
	t.Helper()
	if node.Kind == yaml.DocumentNode {
		node = node.Content[0]
	}
	for i := 0; i < len(node.Content); i += 2 {
		if node.Content[i].Value == key {
			return node.Content[i+1]
		}
	}
	t.Fatalf("archive field %q not found", key)
	return nil
}

func archiveTestRecord(t *testing.T, nodes []*yaml.Node, kind, collection string) *yaml.Node {
	t.Helper()
	for _, node := range nodes[1:] {
		if archiveTestField(t, node, "kind").Value == kind && (collection == "" || archiveTestField(t, node, "collection").Value == collection) {
			return node
		}
	}
	t.Fatalf("archive record %q/%q not found", kind, collection)
	return nil
}
