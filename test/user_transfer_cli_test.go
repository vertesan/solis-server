package test

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vertesan/solis-server/internal/command/makino"
	"github.com/vertesan/solis-server/internal/makino/masterdata"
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
	args := []string{"user", "export", "--official", "--file", output, "--credentials", credentialFile, "--app-version", "6.1.0", "--master-version", "test-version", "--platform", "Android"}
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
	for _, args := range [][]string{
		{"user", "export", "--file", output, "--id", testConfig.TestUserPublicId},
		{"user", "import", "--file", output},
		{"user", "import", "--official", "--file", output, "--dry-run"},
	} {
		stdout, _, err := run(args...)
		if !errors.Is(err, masterdata.ErrOwnershipBusy) || stdout != "" {
			t.Fatalf("transfer bypassed offline ownership guard: %v", err)
		}
	}
}
