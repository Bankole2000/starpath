// Package smoke is the smoke suite: M1's (TC-011, and TC-000's commands) runs the built
// starpath binary, as an operator would, through init, doctor, up, data import --synthetic,
// status, down, up, data versions and down against real Docker; M2's (TC-020, TC-029, in
// m2_test.go) runs between status and down, against the started gateway and mcp service.
// Run it with `task smoke`, which builds the binary and the pipeline, gateway and mcp images
// first; it is skipped unless STARPATH_SMOKE_BIN names the binary. No step needs an AI
// provider or network access beyond Docker's image pulls.
package smoke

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
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Bankole2000/starpath/packages/contracts"
)

type run struct {
	args           []string
	code           int
	stdout, stderr string
}

// starpath runs the binary with the deployment's configuration.
func starpath(t *testing.T, bin, dir string, args ...string) run {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	args = append(args, "--config", filepath.Join(dir, "starpath.yaml"))
	cmd := exec.CommandContext(ctx, bin, args...) //nolint:gosec // G204: the binary under test
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	err := cmd.Run()
	r := run{args: args, stdout: out.String(), stderr: errOut.String()}
	var ee *exec.ExitError
	switch {
	case err == nil:
	case errors.As(err, &ee):
		r.code = ee.ExitCode()
	default:
		t.Fatalf("starpath %v: %v", args, err)
	}
	t.Logf("starpath %s: exit %d", strings.Join(args, " "), r.code)
	return r
}

// ok fails the suite unless the step exited 0 with one JSON document of schema on stdout.
func ok(t *testing.T, schema string, r run) map[string]any {
	t.Helper()
	if r.code != 0 {
		t.Fatalf("starpath %v: exit %d\nstdout:\n%s\nstderr:\n%s", r.args, r.code, r.stdout, r.stderr)
	}
	dec := json.NewDecoder(strings.NewReader(r.stdout))
	var v any
	if err := dec.Decode(&v); err != nil {
		t.Fatalf("starpath %v: stdout is not JSON: %v\n%s", r.args, err, r.stdout)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		t.Fatalf("starpath %v: stdout holds more than one document:\n%s", r.args, r.stdout)
	}
	if err := contracts.Validate(schema, v); err != nil {
		t.Fatalf("starpath %v: not a %s document: %v\n%s", r.args, schema, err, r.stdout)
	}
	return v.(map[string]any)
}

func healthy(t *testing.T, step string, status map[string]any) {
	t.Helper()
	if status["healthy"] != true {
		t.Fatalf("%s: the deployment is not healthy: %v", step, status)
	}
	for _, s := range status["services"].([]any) {
		if svc := s.(map[string]any); svc["health"] != "healthy" {
			t.Fatalf("%s: %s is %v", step, svc["name"], svc["health"])
		}
	}
}

func TestSmoke(t *testing.T) {
	bin := os.Getenv("STARPATH_SMOKE_BIN")
	if bin == "" {
		t.Skip("STARPATH_SMOKE_BIN is not set: run `task smoke`")
	}
	if _, err := os.Stat(bin); err != nil {
		t.Fatalf("STARPATH_SMOKE_BIN: %v", err)
	}
	dir := t.TempDir()
	suffix := make([]byte, 3)
	_, _ = rand.Read(suffix)
	name := "smoke-" + hex.EncodeToString(suffix)

	ok(t, contracts.SchemaInitResult, starpath(t, bin, dir, "init", "--dir", dir, "--name", name, "--json"))
	t.Cleanup(func() {
		if r := starpath(t, bin, dir, "down", "--volumes", "--yes", "--non-interactive"); r.code != 0 {
			t.Logf("cleanup: down --volumes: exit %d\n%s", r.code, r.stderr)
		}
	})

	doctor := ok(t, contracts.SchemaDoctorReport, starpath(t, bin, dir, "doctor", "--json", "--non-interactive"))
	t.Logf("doctor: %v", doctor["checks"])

	healthy(t, "up", ok(t, contracts.SchemaStatus, starpath(t, bin, dir, "up", "--json", "--non-interactive")))

	version := ok(t, contracts.SchemaDatasetVersion, starpath(t, bin, dir, "data", "import", "--synthetic", "--json", "--non-interactive"))
	id, _ := version["id"].(string)
	if version["validation"].(map[string]any)["ok"] != true {
		t.Fatalf("data import: the synthetic dataset did not validate: %v", version)
	}

	status := ok(t, contracts.SchemaStatus, starpath(t, bin, dir, "status", "--json", "--non-interactive"))
	healthy(t, "status", status)
	for _, want := range []string{"postgres", "redis", "gateway", "mcp", "pipeline"} {
		if !slices.ContainsFunc(status["services"].([]any), func(s any) bool { return s.(map[string]any)["name"] == want }) {
			t.Fatalf("status: no %s service: %v", want, status)
		}
	}

	m2(t, bin, dir, name)

	ok(t, contracts.SchemaDownResult, starpath(t, bin, dir, "down", "--json", "--non-interactive"))
	healthy(t, "second up", ok(t, contracts.SchemaStatus, starpath(t, bin, dir, "up", "--json", "--non-interactive")))

	list := ok(t, contracts.SchemaDatasetVersionList, starpath(t, bin, dir, "data", "versions", "--json", "--non-interactive"))
	found := false
	for _, v := range list["versions"].([]any) {
		found = found || v.(map[string]any)["id"] == id
	}
	if !found {
		t.Fatalf("data versions after down and up does not list %s: %v", id, list)
	}

	ok(t, contracts.SchemaDownResult, starpath(t, bin, dir, "down", "--json", "--non-interactive"))
}
