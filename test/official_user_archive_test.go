package test

import (
	"bytes"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vertesan/solis-server/internal/makino/usertransfer"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/proto/ptransaction"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
)

func officialArchiveFixture() *usertransfer.OfficialSnapshot {
	identity := &ptransaction.UserPublic{PublicUserId: testConfig.TestUserPublicId, ServerUserId: testConfig.TestUserSuid}
	return &usertransfer.OfficialSnapshot{
		AppVersion: "6.1.0", MasterVersion: "official-test-version", Platform: "Android", CapturedAt: time.Unix(1790000000, 0).UTC(),
		UserPublic: identity,
		UserGet: &papi.UserGetResponse{
			UserPublic: identity, User: &ptransaction.User{Name: "test", GameStartTime: 9007199254740993},
			Items: []*ptransaction.UserItem{{ItemId: "test-item", Amount: math.MaxInt64}},
		},
		HomeEnter: &papi.HomeEnterResponse{CurrentMainAreaId: "test-area"},
	}
}

func TestOfficialUserArchiveRoundTripScenario(t *testing.T) {
	file := filepath.Join(t.TempDir(), "official.yaml")
	snapshot := officialArchiveFixture()
	if err := usertransfer.WriteOfficialArchive(file, false, snapshot); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("archive mode = %o, want 600", info.Mode().Perm())
	}
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(data, []byte(`"9007199254740993"`)) || !bytes.Contains(data, []byte(`"9223372036854775807"`)) {
		t.Fatal("protobuf int64 values were not written as exact strings")
	}
	restored, err := usertransfer.ReadOfficialArchive(file)
	if err != nil {
		t.Fatal(err)
	}
	if !proto.Equal(restored.UserPublic, snapshot.UserPublic) || !proto.Equal(restored.UserGet, snapshot.UserGet) || !proto.Equal(restored.HomeEnter, snapshot.HomeEnter) ||
		restored.AppVersion != snapshot.AppVersion || restored.MasterVersion != snapshot.MasterVersion || restored.Platform != snapshot.Platform || !restored.CapturedAt.Equal(snapshot.CapturedAt) {
		t.Fatal("official YAML round trip changed snapshot data")
	}
	snapshot.UserGet.User.Name = "replacement"
	if err := usertransfer.WriteOfficialArchive(file, false, snapshot); err == nil {
		t.Fatal("existing export overwritten without force")
	}
	unchanged, err := os.ReadFile(file)
	if err != nil || !bytes.Equal(data, unchanged) {
		t.Fatal("refused overwrite changed existing archive")
	}
	if err := os.Chmod(file, 0644); err != nil {
		t.Fatal(err)
	}
	if err := usertransfer.WriteOfficialArchive(file, true, snapshot); err != nil {
		t.Fatal(err)
	}
	restored, err = usertransfer.ReadOfficialArchive(file)
	if err != nil || restored.UserGet.GetUser().GetName() != "replacement" {
		t.Fatal("forced export did not publish the replacement snapshot")
	}
	info, err = os.Stat(file)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("forced replacement did not restore private permissions")
	}
	symlink := filepath.Join(filepath.Dir(file), "linked.yaml")
	if err := os.Symlink(file, symlink); err != nil {
		t.Fatal(err)
	}
	if err := usertransfer.WriteOfficialArchive(symlink, true, snapshot); err == nil {
		t.Fatal("export followed a symlink")
	}
	if _, err := usertransfer.ReadOfficialArchive(symlink); err == nil {
		t.Fatal("import followed a symlink")
	}
}

func TestOfficialUserArchiveRejectsMalformedScenario(t *testing.T) {
	directory := t.TempDir()
	file := filepath.Join(directory, "valid.yaml")
	if err := usertransfer.WriteOfficialArchive(file, false, officialArchiveFixture()); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	documents := strings.Split(string(data), "---\n")
	if len(documents) != 5 {
		t.Fatalf("unexpected archive document count %d", len(documents))
	}
	const secret = "archive-error-must-not-echo-this-value"
	mutations := map[string]func([]string) []string{
		"unknown header": func(d []string) []string { d[0] += "futureField: " + secret + "\n"; return d },
		"wrong source": func(d []string) []string {
			d[0] = strings.Replace(d[0], "source: official", "source: solis", 1)
			return d
		},
		"unknown protobuf field": func(d []string) []string { d[3] = "kind: userGet\ndata: {futureField: " + secret + "}\n"; return d },
		"unknown record field":   func(d []string) []string { d[3] = "kind: userGet\nfutureField: " + secret + "\ndata: {}\n"; return d },
		"alias": func(d []string) []string {
			d[3] = "kind: userGet\ndata: {user: {name: &value " + secret + ", emblemId: *value}}\n"
			return d
		},
		"duplicate protobuf field": func(d []string) []string {
			d[3] = "kind: userGet\ndata: {user: {name: test, name: " + secret + "}}\n"
			return d
		},
		"duplicate record": func(d []string) []string { return append(d[:4], d[1], d[4]) },
		"integer overflow": func(d []string) []string {
			d[3] = "kind: userGet\ndata: {user: {gameStartTime: 9223372036854775808}}\n"
			return d
		},
		"missing end":     func(d []string) []string { return d[:4] },
		"trailing record": func(d []string) []string { return append(d, "kind: userGet\ndata: {}\n") },
		"wrong end count": func(d []string) []string { d[4] = "kind: end\ndocuments: 2\n"; return d },
	}
	for name, mutate := range mutations {
		t.Run(name, func(t *testing.T) {
			badFile := filepath.Join(directory, strings.ReplaceAll(name, " ", "-")+".yaml")
			modified := mutate(append([]string(nil), documents...))
			if err := os.WriteFile(badFile, []byte(strings.Join(modified, "---\n")), 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := usertransfer.ReadOfficialArchive(badFile); err == nil {
				t.Fatal("malformed archive accepted")
			} else if strings.Contains(err.Error(), secret) {
				t.Fatal("archive diagnostics exposed a supplied value")
			}
		})
	}
	unknown := protowire.AppendVarint(protowire.AppendTag(nil, 50000, protowire.VarintType), 1)
	snapshot := officialArchiveFixture()
	snapshot.UserGet.User.ProtoReflect().SetUnknown(unknown)
	unknownFile := filepath.Join(directory, "unknown-wire.yaml")
	if err := usertransfer.WriteOfficialArchive(unknownFile, false, snapshot); err == nil {
		t.Fatal("unknown nested wire fields would be lost silently")
	}
	if _, err := os.Stat(unknownFile); !os.IsNotExist(err) {
		t.Fatal("failed export published a partial archive")
	}
}
