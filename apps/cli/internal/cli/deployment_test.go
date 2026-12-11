package cli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Bankole2000/starpath/packages/contracts"
)

// TC-001 through the command line: init, init again, then config validate on the result
// and on a configuration with a wrong type and a missing required setting.
func TestInitThenConfigValidate(t *testing.T) {
	dir := t.TempDir()
	r := starpath(t, "init", "--dir", dir, "--name", "demo", "--json")
	if r.code != 0 {
		t.Fatalf("init: exit %d: %s %s", r.code, r.stdout, r.stderr)
	}
	if err := contracts.Validate(contracts.SchemaInitResult, oneJSONDocument(t, r.stdout)); err != nil {
		t.Fatal(err)
	}

	r = starpath(t, "init", "--dir", dir, "--json")
	if r.code != 1 || !strings.Contains(r.stdout, "DEPLOYMENT_EXISTS") {
		t.Fatalf("second init: exit %d: %s", r.code, r.stdout)
	}

	cfg := filepath.Join(dir, "starpath.yaml")
	r = starpath(t, "config", "validate", "--config", cfg, "--json")
	if r.code != 0 {
		t.Fatalf("validate: exit %d: %s", r.code, r.stdout)
	}
	doc := oneJSONDocument(t, r.stdout)
	if err := contracts.Validate(contracts.SchemaConfigValidation, doc); err != nil {
		t.Fatal(err)
	}

	// A wrong type (port as text) and a missing required setting (deployment.name).
	bad := "deployment:\n  dataDir: ./data\npostgres:\n  port: \"five\"\n"
	if err := os.WriteFile(cfg, []byte(bad), 0o600); err != nil {
		t.Fatal(err)
	}
	r = starpath(t, "config", "validate", "--config", cfg, "--json")
	if r.code != 2 {
		t.Fatalf("invalid config: exit %d, want 2: %s", r.code, r.stdout)
	}
	body := oneJSONDocument(t, r.stdout)
	if err := contracts.Validate(contracts.SchemaError, body); err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, p := range body.(map[string]any)["error"].(map[string]any)["details"].(map[string]any)["problems"].([]any) {
		paths = append(paths, p.(map[string]any)["path"].(string))
	}
	joined := strings.Join(paths, " ")
	if !strings.Contains(joined, "/postgres/port") || !strings.Contains(joined, "/deployment") {
		t.Fatalf("problems at %v, want /postgres/port and /deployment (missing name)", paths)
	}

	// Text mode lists each problem on stderr.
	r = starpath(t, "config", "validate", "--config", cfg)
	if r.code != 2 || !strings.Contains(r.stderr, "/postgres/port") || r.stdout != "" {
		t.Fatalf("text mode: exit %d, stdout %q, stderr %q", r.code, r.stdout, r.stderr)
	}
}

func TestConfigValidateWithoutAFile(t *testing.T) {
	r := starpath(t, "config", "validate", "--config", filepath.Join(t.TempDir(), "starpath.yaml"), "--json")
	if r.code != 2 || !strings.Contains(r.stdout, "CONFIG_NOT_FOUND") {
		t.Fatalf("exit %d: %s", r.code, r.stdout)
	}
}

type downDocker struct{}

func (downDocker) Run(context.Context, string, ...string) (string, error) {
	return "", errors.New("Cannot connect to the Docker daemon")
}

// TC-002 through the command line: Docker stopped gives the report on stdout and exit 3.
func TestDoctorWithDockerStopped(t *testing.T) {
	dir := t.TempDir()
	if r := starpath(t, "init", "--dir", dir); r.code != 0 {
		t.Fatal(r.stderr)
	}
	r := runCLI(t, Env{Runner: downDocker{}}, nil, "doctor", "--config", filepath.Join(dir, "starpath.yaml"), "--json", "--non-interactive")
	if r.code != 3 {
		t.Fatalf("exit %d, want 3: %s %s", r.code, r.stdout, r.stderr)
	}
	doc := oneJSONDocument(t, r.stdout)
	if err := contracts.Validate(contracts.SchemaDoctorReport, doc); err != nil {
		t.Fatal(err)
	}
	if doc.(map[string]any)["ok"] != false || !strings.Contains(r.stderr, "DOCKER_UNAVAILABLE") {
		t.Fatalf("report %v, stderr %q", doc, r.stderr)
	}

	r = runCLI(t, Env{Runner: downDocker{}}, nil, "doctor", "--config", filepath.Join(dir, "starpath.yaml"))
	if r.code != 3 || !strings.Contains(r.stdout, "fix: Start Docker") {
		t.Fatalf("text mode: exit %d: %s", r.code, r.stdout)
	}
}
