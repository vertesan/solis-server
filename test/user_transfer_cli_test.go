package test

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/vertesan/solis-server/internal/command/makino"
	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"github.com/vertesan/solis-server/internal/makino/masterdata"
	"github.com/vertesan/solis-server/internal/makino/usertransfer"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/utils/config"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

func TestMakinoUserTransferCLISafetyScenario(t *testing.T) {
	// Every tested path must stop before Connect/Disconnect. Besides avoiding
	// writes, this preserves the shared test database handle for other scenarios.
	t.Setenv("SOLIS_DB_USERNAME", "")
	directory := t.TempDir()
	output := filepath.Join(directory, "user.yaml")
	run := func(args ...string) (string, string, error) {
		t.Helper()
		var stdout, stderr bytes.Buffer
		err := makino.Run(t.Context(), args, &stdout, &stderr)
		return stdout.String(), stderr.String(), err
	}
	for _, command := range []string{"import", "export"} {
		_, help, err := run("user", command, "--help")
		if err != nil || !strings.Contains(help, "--file PATH") || !strings.Contains(help, "official") {
			t.Fatalf("missing %s command help", command)
		}
	}
	for _, args := range [][]string{
		{"user", "import"}, {"user", "export"},
		{"user", "export", "--file", "-", "--id", testConfig.TestUserPublicId},
		{"user", "export", "--file", output},
		{"user", "export", "--file", output, "--id", testConfig.TestUserPublicId, "--suid", testConfig.TestUserSuid},
		{"user", "export", "--official", "--file", output, "--id", testConfig.TestUserPublicId},
		{"user", "export", "--file", output, "--id", testConfig.TestUserPublicId, "--credentials", "unused.json"},
		{"user", "import", "--file", output, "--id", testConfig.TestUserPublicId},
		{"user", "import", "--file", output, "--force"},
		{"user", "export", "--file", output, "--dry-run"},
		{"user", "export", "--file", output, "--id", testConfig.TestUserPublicId, "unexpected"},
	} {
		stdout, _, err := run(args...)
		if err == nil || stdout != "" {
			t.Fatalf("invalid user transfer command accepted: %v", args)
		}
	}
	if _, err := os.Stat(output); !os.IsNotExist(err) {
		t.Fatal("rejected command created export output")
	}

	const secret = "local-credential-secret-never-in-cli-output"
	claims, err := json.Marshal(map[string]any{"iss": "https://securetoken.google.com/solis-firebase", "aud": "solis-firebase", "user_id": "test", "sub": "test", "exp": time.Now().Add(time.Hour).Unix()})
	if err != nil {
		t.Fatal(err)
	}
	token := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"RS256"}`)) + "." + base64.RawURLEncoding.EncodeToString(claims) + "." + base64.RawURLEncoding.EncodeToString([]byte(secret))
	credential, err := json.Marshal(map[string]string{"id_token": token, "refresh_token": secret})
	if err != nil {
		t.Fatal(err)
	}
	credentialFile := filepath.Join(directory, "user.json")
	if err := os.WriteFile(credentialFile, credential, 0600); err != nil {
		t.Fatal(err)
	}
	args := []string{"user", "export", "--official", "--file", output, "--credentials", credentialFile, "--app-version", "6.1.1", "--master-version", "test-version", "--platform", "Android"}
	stdout, stderr, err := run(args...)
	if err == nil || !strings.Contains(err.Error(), "issued by Solis") {
		t.Fatalf("local credential did not stop official export before network: %v", err)
	}
	for _, value := range []string{secret, token} {
		if strings.Contains(stdout+stderr+err.Error(), value) {
			t.Fatal("CLI disclosed credential")
		}
	}
	if stdout != "" {
		t.Fatal("rejected official export printed a result")
	}
	if _, err := os.Stat(output); !os.IsNotExist(err) {
		t.Fatal("failed official export published output")
	}
	unchanged, err := os.ReadFile(credentialFile)
	if err != nil || !bytes.Equal(unchanged, credential) {
		t.Fatal("CLI modified source credential")
	}

	t.Setenv("SOLIS_RESOURCE_DIR", filepath.Join(directory, "resources"))
	owner, err := masterdata.AcquireOwnership()
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close()
	const adminToken = "transfer-admin-test-token"
	var calls atomic.Int32
	busy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+adminToken {
			t.Error("online transfer omitted admin authorization")
		}
		if calls.Add(1) == 1 {
			w.WriteHeader(http.StatusUnauthorized)
		} else {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
		io.WriteString(w, adminToken)
	}))
	defer busy.Close()
	args = []string{"--server", busy.URL, "user", "export", "--file", output, "--id", testConfig.TestUserPublicId}
	t.Setenv("SOLIS_ADMIN_AUTH", "")
	if stdout, _, err := run(args...); err == nil || stdout != "" || calls.Load() != 0 {
		t.Fatal("online transfer proceeded without admin credentials")
	}
	t.Setenv("SOLIS_ADMIN_AUTH", adminToken)
	for i, code := range []int{http.StatusUnauthorized, http.StatusServiceUnavailable} {
		stdout, stderr, err = run(args...)
		if err == nil || !strings.Contains(err.Error(), strconv.Itoa(code)) ||
			stdout != "" || calls.Load() != int32(i+1) || strings.Contains(stderr+err.Error(), adminToken) {
			t.Fatalf("incorrect online export failure for HTTP %d", code)
		}
	}
	if _, err := os.Stat(output); !os.IsNotExist(err) {
		t.Fatal("failed online export published an archive")
	}
	if _, err := usertransfer.StagedArchivePath("directory/other"); err == nil {
		t.Fatal("transfer accepted a pathname as its staging ID")
	}
	id, staged, err := usertransfer.NewArchiveStage()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Dir(staged)); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(directory, filepath.Dir(staged)); err != nil {
		t.Fatal(err)
	}
	if _, err := usertransfer.StagedArchivePath(id); err == nil {
		t.Fatal("transfer followed a symlink staging directory")
	}
}

func TestMakinoOnlineUserTransferScenario(t *testing.T) {
	setupTestUser(t)
	ctx := t.Context()
	id, suid := testConfig.TestUserPublicId, testConfig.TestUserSuid
	dir := t.TempDir()
	native, official := filepath.Join(dir, "native.yaml"), filepath.Join(dir, "official.yaml")
	photoDir := filepath.Join(config.GetResourceDir(), "Photo", id)
	if err := os.MkdirAll(photoDir, 0700); err != nil {
		t.Fatal(err)
	}
	photo := archiveTestJPEG(t, 2)
	writeArchiveTestPhoto(t, photoDir, "online-backup", photo)

	user := profileCall(t, papi.NewUserClient(testConfig.GrpcConn).Get, &papi.Empty{})
	snapshot := officialArchiveFixture()
	snapshot.UserGet = &papi.UserGetResponse{
		UserPublic: user.UserPublic, User: user.User, Profile: user.Profile,
		Cards: user.Cards, Characters: user.Characters, Balance: user.Balance,
	}
	if err := usertransfer.WriteOfficialArchive(official, false, snapshot); err != nil {
		t.Fatal(err)
	}

	// The CLI must use the running server. The integration process already
	// has its own connection for checking the restored data.
	t.Setenv("SOLIS_DB_USERNAME", "")
	transfer := func(args ...string) (usertransfer.ImportResult, error) {
		var result usertransfer.ImportResult
		var stdout bytes.Buffer
		err := makino.Run(ctx, append([]string{"--server", testConfig.HttpUrl, "user"}, args...), &stdout, io.Discard)
		if err != nil {
			if stdout.Len() != 0 {
				t.Error("failed transfer printed a result")
			}
			return result, err
		}
		if err := json.Unmarshal(stdout.Bytes(), &result); err != nil || result.PublicUserID != id || result.ServerUserID != suid {
			t.Errorf("online %s returned an invalid transfer summary: %v", args[0], err)
		}
		return result, nil
	}
	run := func(fail bool, args ...string) usertransfer.ImportResult {
		t.Helper()
		result, err := transfer(args...)
		if (err != nil) != fail {
			t.Fatalf("unexpected result from online %s: %v", args[0], err)
		}
		return result
	}
	clearUser := func() {
		t.Helper()
		if err := deleteConfiguredTestUser(); err != nil {
			t.Fatal(err)
		}
	}
	assertAbsent := func() {
		t.Helper()
		if _, err := opuser.GetUserAuthByServerId(ctx, suid); !errors.Is(err, mongo.ErrNoDocuments) {
			t.Fatalf("dry-run changed account state: %v", err)
		}
		if _, err := os.Lstat(photoDir); !os.IsNotExist(err) {
			t.Fatalf("dry-run published photos: %v", err)
		}
	}
	digest := backupStorageDigest(t, ctx, suid)
	exported := run(false, "export", "--id", id, "--file", native)
	if exported.Files != 1 || exported.Documents == 0 {
		t.Fatal("online export omitted documents or photo")
	}
	run(true, "import", "--file", native)
	if backupStorageDigest(t, ctx, suid) != digest {
		t.Fatal("rejected import changed the existing account")
	}
	clearUser()
	run(false, "import", "--file", native, "--dry-run")
	assertAbsent()
	// A simultaneous restore must not overwrite the winner or remove its photos.
	type attempt struct {
		result usertransfer.ImportResult
		err    error
	}
	done := make(chan attempt, 2)
	for range 2 {
		go func() {
			result, err := transfer("import", "--file", native)
			done <- attempt{result, err}
		}()
	}
	first, second := <-done, <-done
	if (first.err == nil) == (second.err == nil) {
		t.Fatalf("expected one successful import: %v, %v", first.err, second.err)
	}
	restored := first.result
	if first.err != nil {
		restored = second.result
	}
	if restored.Documents != exported.Documents || restored.Files != exported.Files || backupStorageDigest(t, ctx, suid) != digest {
		t.Fatal("online restore changed the archived account")
	}
	if data, err := os.ReadFile(filepath.Join(photoDir, "online-backup.jpg")); err != nil || !bytes.Equal(data, photo) {
		t.Fatalf("online restore lost the archived photo: %v", err)
	}
	clearUser()
	run(false, "import", "--official", "--file", official, "--dry-run")
	assertAbsent()
	result := run(false, "import", "--official", "--file", official, "--password", testConfig.TestUserPass)
	if result.Password != testConfig.TestUserPass || result.Documents == 0 || len(result.Warnings) == 0 {
		t.Fatal("online official import lost its summary or transfer credentials")
	}
	run(true, "import", "--official", "--file", official)
	got := profileCall(t, papi.NewUserClient(testConfig.GrpcConn).Get, &papi.Empty{})
	if got.GetUserPublic().GetServerUserId() != suid || got.GetUser().GetName() != snapshot.UserGet.User.Name {
		t.Fatal("the running game server could not load the imported account")
	}
}
