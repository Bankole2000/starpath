// Package e2e runs the starpath command against real Docker: init, up, data import, status,
// logs, down (TC-003..TC-007, TC-010). It needs Docker with Compose and the pipeline, gateway
// and mcp images, so it runs only with STARPATH_E2E=1 (CI's e2e job):
// STARPATH_E2E_PIPELINE_IMAGE names the pipeline image as repository:tag, e.g.
// starpath-pipeline:e2e, and STARPATH_E2E_GATEWAY_IMAGE and STARPATH_E2E_MCP_IMAGE the
// others as whole references (by default, the pipeline's repository with -gateway or -mcp in
// place of -pipeline, and its tag).
package e2e

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Bankole2000/starpath/apps/cli/internal/cli"
	"github.com/Bankole2000/starpath/packages/contracts"
)

type result struct {
	code           int
	stdout, stderr string
}

func starpath(t *testing.T, dir string, args ...string) result {
	t.Helper()
	var out, errOut bytes.Buffer
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	code := cli.Run(ctx, cli.Env{
		Args:   append(args, "--config", filepath.Join(dir, "starpath.yaml")),
		Stdin:  strings.NewReader(""),
		Stdout: &out,
		Stderr: &errOut,
		Getenv: os.Getenv,
		Build:  cli.BuildInfo{Version: "e2e"},
	})
	return result{code: code, stdout: out.String(), stderr: errOut.String()}
}

func oneDocument(t *testing.T, schema string, r result) map[string]any {
	t.Helper()
	dec := json.NewDecoder(strings.NewReader(r.stdout))
	var v any
	if err := dec.Decode(&v); err != nil {
		t.Fatalf("stdout is not JSON: %v\nstdout %s\nstderr %s", err, r.stdout, r.stderr)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		t.Fatalf("stdout holds more than one document:\n%s", r.stdout)
	}
	if err := contracts.Validate(schema, v); err != nil {
		t.Fatalf("not a %s document: %v\n%s", schema, err, r.stdout)
	}
	return v.(map[string]any)
}

func check(t *testing.T, doc map[string]any, service, name string) map[string]any {
	t.Helper()
	for _, s := range doc["services"].([]any) {
		if s.(map[string]any)["name"] != service {
			continue
		}
		for _, c := range s.(map[string]any)["checks"].([]any) {
			if c.(map[string]any)["name"] == name {
				return c.(map[string]any)
			}
		}
	}
	t.Fatalf("no %s check of %s in %v", name, service, doc)
	return nil
}

func compose(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "docker", append([]string{"compose", "--project-directory", dir, "-f", filepath.Join(dir, "compose.yaml")}, args...)...) //nolint:gosec // G204: test-only fixed commands
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("docker compose %v: %v\n%s", args, err, out)
	}
}

func TestDeploymentLifecycle(t *testing.T) {
	if os.Getenv("STARPATH_E2E") != "1" {
		t.Skip("STARPATH_E2E is not 1: needs Docker and a pipeline image")
	}
	image := os.Getenv("STARPATH_E2E_PIPELINE_IMAGE")
	repo, tag, ok := strings.Cut(image, ":")
	if !ok {
		t.Fatal("STARPATH_E2E_PIPELINE_IMAGE must be repository:tag")
	}
	// Compose takes these from the process over .env: the local pipeline image and its tag
	// (which also tags the locally built PostGIS image).
	t.Setenv("STARPATH_PIPELINE_IMAGE", repo)
	t.Setenv("STARPATH_VERSION", tag)
	// `up` starts the gateway and mcp too; the process environment wins over the
	// deployment's own settings in Compose.
	for v, service := range map[string]string{"STARPATH_GATEWAY_IMAGE": "gateway", "STARPATH_MCP_IMAGE": "mcp"} {
		ref := os.Getenv("STARPATH_E2E_" + strings.TrimPrefix(v, "STARPATH_"))
		if ref == "" {
			ref = strings.Replace(repo, "pipeline", service, 1) + ":" + tag
		}
		t.Setenv(v, ref)
	}

	dir := t.TempDir()
	suffix := make([]byte, 3)
	_, _ = rand.Read(suffix)
	name := "e2e-" + hex.EncodeToString(suffix)
	r := starpath(t, dir, "init", "--dir", dir, "--name", name, "--json")
	if r.code != 0 {
		t.Fatalf("init: exit %d %s %s", r.code, r.stdout, r.stderr)
	}
	dataDir := oneDocument(t, contracts.SchemaInitResult, r)["dataDir"].(string)
	t.Cleanup(func() {
		r := starpath(t, dir, "down", "--volumes", "--yes", "--non-interactive")
		if r.code != 0 {
			t.Logf("cleanup down: exit %d %s", r.code, r.stderr)
		}
	})

	// TC-003: up applies migrations and waits for health.
	r = starpath(t, dir, "up", "--json", "--non-interactive")
	if r.code != 0 {
		t.Fatalf("up: exit %d\n%s\n%s", r.code, r.stdout, r.stderr)
	}
	if doc := oneDocument(t, contracts.SchemaStatus, r); doc["healthy"] != true {
		t.Fatalf("up: not healthy: %v", doc)
	}

	// TC-007: the synthetic dataset imports offline as one validated version; TC-010: it is
	// listed and validates.
	r = starpath(t, dir, "data", "import", "--synthetic", "--json", "--non-interactive")
	if r.code != 0 {
		t.Fatalf("data import: exit %d\n%s\n%s", r.code, r.stdout, r.stderr)
	}
	version := oneDocument(t, contracts.SchemaDatasetVersion, r)
	id := version["id"].(string)
	if version["sourceUrl"] != "synthetic:synthville" || version["validation"].(map[string]any)["ok"] != true {
		t.Fatalf("data import: %v", version)
	}
	listed(t, dir, id)
	if r = starpath(t, dir, "data", "validate", id, "--json"); r.code != 0 {
		t.Fatalf("data validate: exit %d\n%s\n%s", r.code, r.stdout, r.stderr)
	}

	// TC-005: status --json --non-interactive is one status document, nothing on stdout but
	// it, no prompt; an invalid command is one error body with exit 2.
	r = starpath(t, dir, "status", "--json", "--non-interactive")
	if r.code != 0 {
		t.Fatalf("status: exit %d\n%s", r.code, r.stdout)
	}
	oneDocument(t, contracts.SchemaStatus, r)
	if bad := starpath(t, dir, "no-such-command", "--json"); bad.code != 2 {
		t.Fatalf("invalid command: exit %d", bad.code)
	} else {
		oneDocument(t, contracts.SchemaError, bad)
	}

	// TC-004: the pipeline's logs are structured, carry request IDs and no secret.
	r = starpath(t, dir, "logs", "pipeline", "--since", "5m", "--json")
	if r.code != 0 {
		t.Fatalf("logs: exit %d %s", r.code, r.stdout)
	}
	logs := oneDocument(t, contracts.SchemaLogs, r)
	lines := logs["lines"].([]any)
	if len(lines) == 0 {
		t.Fatal("no pipeline log lines")
	}
	for _, l := range lines {
		if id, _ := l.(map[string]any)["request_id"].(string); !strings.HasPrefix(id, "req_") {
			t.Fatalf("a line without a request ID: %v", l)
		}
	}
	for _, secret := range []string{"postgres_password", "redis_password"} {
		b, err := os.ReadFile(filepath.Join(dir, "secrets", secret))
		if err != nil {
			t.Fatal(err)
		}
		for _, out := range []string{r.stdout, starpath(t, dir, "logs", "postgres").stdout, starpath(t, dir, "logs", "redis").stdout} {
			if strings.Contains(out, strings.TrimSpace(string(b))) {
				t.Fatalf("%s appears in the logs", secret)
			}
		}
	}

	// TC-006: with Redis stopped, status shows the pipeline's failing Redis check, exit 4.
	compose(t, dir, "stop", "redis")
	r = starpath(t, dir, "status", "--json", "--non-interactive")
	if r.code != 4 {
		t.Fatalf("status with redis stopped: exit %d\n%s\n%s", r.code, r.stdout, r.stderr)
	}
	doc := oneDocument(t, contracts.SchemaStatus, r)
	if doc["healthy"] != false || check(t, doc, "pipeline", "redis")["ok"] != false {
		t.Fatalf("status with redis stopped: %v", doc)
	}

	// TC-003: after down and up, the data is still there (the schema needs no migration).
	r = starpath(t, dir, "down", "--json")
	if r.code != 0 || oneDocument(t, contracts.SchemaDownResult, r)["volumesRemoved"] != false {
		t.Fatalf("down: exit %d %s", r.code, r.stdout)
	}
	r = starpath(t, dir, "up", "--json", "--non-interactive")
	if r.code != 0 {
		t.Fatalf("second up: exit %d\n%s\n%s", r.code, r.stdout, r.stderr)
	}
	if !strings.Contains(r.stderr, "(0 migrations applied)") {
		t.Fatalf("the second up should find the schema current (volumes kept): %s", r.stderr)
	}
	listed(t, dir, id)
	if r = starpath(t, dir, "data", "validate", id, "--json"); r.code != 0 {
		t.Fatalf("data validate after down and up: exit %d\n%s\n%s", r.code, r.stdout, r.stderr)
	}

	// TC-010: a changed stored file fails validation with the check as the document.
	stored := filepath.Join(dataDir, "sources", id+".osm.pbf")
	f, err := os.OpenFile(stored, os.O_WRONLY|os.O_APPEND, 0) //nolint:gosec // G304: the test's own deployment
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString("corrupted")
	_ = f.Close()
	r = starpath(t, dir, "data", "validate", id, "--json")
	if r.code != 1 || !strings.Contains(r.stderr, "DATASET_CHECKSUM_MISMATCH") {
		t.Fatalf("validate a corrupted file: exit %d\n%s\n%s", r.code, r.stdout, r.stderr)
	}
	if doc := oneDocument(t, contracts.SchemaDatasetCheck, r); doc["ok"] != false {
		t.Fatalf("validate a corrupted file: %v", doc)
	}
}

// listed fails unless `data versions` lists the dataset version id.
func listed(t *testing.T, dir, id string) {
	t.Helper()
	r := starpath(t, dir, "data", "versions", "--json")
	if r.code != 0 {
		t.Fatalf("data versions: exit %d\n%s\n%s", r.code, r.stdout, r.stderr)
	}
	for _, v := range oneDocument(t, contracts.SchemaDatasetVersionList, r)["versions"].([]any) {
		if v.(map[string]any)["id"] == id {
			return
		}
	}
	t.Fatalf("data versions does not list %s:\n%s", id, r.stdout)
}
