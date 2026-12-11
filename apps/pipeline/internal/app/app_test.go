package app

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Bankole2000/starpath/apps/pipeline/internal/dataset"
	"github.com/Bankole2000/starpath/packages/contracts"
	"github.com/Bankole2000/starpath/packages/contracts/gen"
	"github.com/Bankole2000/starpath/packages/core/errs"
)

type result struct {
	code           int
	stdout, stderr string
}

func pipeline(t *testing.T, env map[string]string, args ...string) result {
	t.Helper()
	var out, errOut bytes.Buffer
	code := Run(context.Background(), Env{
		Args:    args,
		Stdout:  &out,
		Stderr:  &errOut,
		Getenv:  func(k string) string { return env[k] },
		Version: "1.2.3",
		Inspect: dataset.Inspect, // in-process; dataset tests cover the child process
	})
	return result{code: code, stdout: out.String(), stderr: errOut.String()}
}

// oneDocument decodes stdout and fails unless it holds exactly one JSON document.
func oneDocument(t *testing.T, stdout string) any {
	t.Helper()
	dec := json.NewDecoder(strings.NewReader(stdout))
	var v any
	if err := dec.Decode(&v); err != nil {
		t.Fatalf("stdout is not JSON: %v\n%s", err, stdout)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		t.Fatalf("stdout holds more than one JSON document:\n%s", stdout)
	}
	return v
}

func errorCode(t *testing.T, doc any) string {
	t.Helper()
	if err := contracts.Validate(contracts.SchemaError, doc); err != nil {
		t.Fatalf("not an error body: %v", err)
	}
	return doc.(map[string]any)["error"].(map[string]any)["code"].(string)
}

// validServiceStatus checks a `pipeline health` document as one service of status.v1.json.
func validServiceStatus(t *testing.T, doc any) map[string]any {
	t.Helper()
	wrapped := map[string]any{"deployment": "test", "healthy": false, "services": []any{doc}}
	if err := contracts.Validate(contracts.SchemaStatus, wrapped); err != nil {
		t.Fatalf("not a status.v1.json service entry: %v", err)
	}
	return doc.(map[string]any)
}

func TestLoadSettings(t *testing.T) {
	dir := t.TempDir()
	pwFile := filepath.Join(dir, "pw")
	if err := os.WriteFile(pwFile, []byte("s3cret-value\r\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := LoadSettings(func(k string) string {
		return map[string]string{
			"STARPATH_DATABASE_URL":           "postgres://starpath@postgres:5432/starpath",
			"STARPATH_DATABASE_PASSWORD_FILE": pwFile,
			"STARPATH_REDIS_URL":              "redis://redis:6379/0",
			"STARPATH_HEALTH_TIMEOUT":         "5s",
		}[k]
	})
	if err != nil {
		t.Fatal(err)
	}
	if s.DatabasePassword != "s3cret-value" || s.RedisPassword != "" || s.HealthTimeout != 5*time.Second ||
		s.MigrateTimeout != DefaultMigrateTimeout || s.DataDir != DefaultDataDir {
		t.Fatalf("unexpected settings: %+v", s)
	}

	_, err = LoadSettings(func(k string) string {
		return map[string]string{
			"STARPATH_REDIS_PASSWORD_FILE": filepath.Join(dir, "missing"),
			"STARPATH_MIGRATE_TIMEOUT":     "soon",
		}[k]
	})
	if !errs.Is(err, gen.ErrConfigInvalid) {
		t.Fatalf("want CONFIG_INVALID, got %v", err)
	}
	problems := errs.From(err).Details["problems"].([]map[string]string)
	var vars []string
	for _, p := range problems {
		vars = append(vars, p["variable"])
	}
	want := "STARPATH_DATABASE_URL STARPATH_REDIS_URL STARPATH_MIGRATE_TIMEOUT STARPATH_REDIS_PASSWORD_FILE"
	if strings.Join(vars, " ") != want {
		t.Fatalf("problems for %v, want %s", vars, want)
	}
}

func TestMissingConfigurationIsOneErrorBody(t *testing.T) {
	r := pipeline(t, nil, "health", "--json")
	if r.code != 2 {
		t.Fatalf("exit %d, want 2", r.code)
	}
	if code := errorCode(t, oneDocument(t, r.stdout)); code != "CONFIG_INVALID" {
		t.Fatalf("code %s", code)
	}
}

func TestUnknownCommandIsAUsageError(t *testing.T) {
	r := pipeline(t, nil, "rebuild-everything")
	if r.code != 2 {
		t.Fatalf("exit %d, want 2", r.code)
	}
	if code := errorCode(t, oneDocument(t, r.stdout)); code != "USAGE_INVALID" {
		t.Fatalf("code %s", code)
	}
}

func TestHelpGoesToStderr(t *testing.T) {
	r := pipeline(t, nil, "--help")
	if r.code != 0 || r.stdout != "" || !strings.Contains(r.stderr, "migrate") {
		t.Fatalf("exit %d, stdout %q", r.code, r.stdout)
	}
}

// TC-006: health exits 4 and names the failing check when Redis is down.
func TestHealthNamesTheFailingCheckWhenRedisIsDown(t *testing.T) {
	env := integrationEnv(t)
	env["STARPATH_REDIS_URL"] = "redis://127.0.0.1:1/0" // nothing listens on port 1
	env["STARPATH_HEALTH_TIMEOUT"] = "2s"
	r := pipeline(t, env, "health", "--json")
	if r.code != 4 {
		t.Fatalf("exit %d, want 4\nstdout %s\nstderr %s", r.code, r.stdout, r.stderr)
	}
	s := validServiceStatus(t, oneDocument(t, r.stdout))
	if s["health"] != "unhealthy" {
		t.Fatalf("health %v", s["health"])
	}
	for _, c := range s["checks"].([]any) {
		c := c.(map[string]any)
		if want := c["name"] != "redis"; c["ok"] != want {
			t.Errorf("check %v ok=%v, want %v", c["name"], c["ok"], want)
		}
	}
	if !strings.Contains(r.stderr, "SERVICE_UNHEALTHY") {
		t.Errorf("stderr should log SERVICE_UNHEALTHY: %s", r.stderr)
	}
}

func TestHealthyWithEveryDependency(t *testing.T) {
	r := pipeline(t, integrationEnv(t), "health", "--json")
	if r.code != 0 {
		t.Fatalf("exit %d\nstdout %s\nstderr %s", r.code, r.stdout, r.stderr)
	}
	s := validServiceStatus(t, oneDocument(t, r.stdout))
	if s["health"] != "healthy" || s["name"] != "pipeline" || s["version"] != "1.2.3" || len(s["checks"].([]any)) != 4 {
		t.Fatalf("unexpected status: %v", s)
	}
}

func TestHealthNeverShowsThePassword(t *testing.T) {
	env := integrationEnv(t)
	pw := filepath.Join(t.TempDir(), "pw")
	const secret = "never-show-this-password"
	if err := os.WriteFile(pw, []byte(secret), 0o600); err != nil {
		t.Fatal(err)
	}
	env["STARPATH_DATABASE_PASSWORD_FILE"] = pw
	env["STARPATH_DATABASE_URL"] = "postgres://nobody@127.0.0.1:1/starpath?sslmode=disable&connect_timeout=1"
	r := pipeline(t, env, "health")
	if r.code != 4 {
		t.Fatalf("exit %d", r.code)
	}
	if strings.Contains(r.stdout+r.stderr, secret) {
		t.Fatalf("the password leaked:\n%s\n%s", r.stdout, r.stderr)
	}
}

func TestMigrateUpAppliesEverythingThenNothing(t *testing.T) {
	env := integrationEnv(t)
	env["STARPATH_DATABASE_URL"] = freshDatabase(t, env["STARPATH_DATABASE_URL"])

	first := pipeline(t, env, "migrate", "up", "--json")
	if first.code != 0 {
		t.Fatalf("exit %d\nstdout %s\nstderr %s", first.code, first.stdout, first.stderr)
	}
	doc := oneDocument(t, first.stdout)
	if err := contracts.Validate(contracts.SchemaMigrationResult, doc); err != nil {
		t.Fatal(err)
	}
	res := doc.(map[string]any)
	if len(res["applied"].([]any)) == 0 || res["version"].(float64) < 1 {
		t.Fatalf("first run: %v", res)
	}

	second := pipeline(t, env, "migrate", "up", "--json")
	doc2 := oneDocument(t, second.stdout).(map[string]any)
	if second.code != 0 || len(doc2["applied"].([]any)) != 0 || doc2["version"] != res["version"] {
		t.Fatalf("second run: exit %d, %v", second.code, doc2)
	}
	if !strings.Contains(first.stderr, `"msg":"migration applied"`) {
		t.Errorf("logs should go to stderr as JSON: %s", first.stderr)
	}
}

func TestMigrateUpWithoutADatabaseIsDatabaseUnavailable(t *testing.T) {
	r := pipeline(t, map[string]string{
		"STARPATH_DATABASE_URL": "postgres://starpath@127.0.0.1:1/starpath?sslmode=disable&connect_timeout=1",
		"STARPATH_REDIS_URL":    "redis://127.0.0.1:1/0",
	}, "migrate", "up")
	if r.code != 4 {
		t.Fatalf("exit %d, want 4: %s", r.code, r.stdout)
	}
	if code := errorCode(t, oneDocument(t, r.stdout)); code != "DATABASE_UNAVAILABLE" {
		t.Fatalf("code %s", code)
	}
}

// ---------- helpers ----------

// integrationEnv points the pipeline at the test PostGIS and Redis, with a temporary data
// directory. It skips the test when STARPATH_TEST_DATABASE_URL or STARPATH_TEST_REDIS_URL
// is unset.
func integrationEnv(t *testing.T) map[string]string {
	t.Helper()
	db, redis := os.Getenv("STARPATH_TEST_DATABASE_URL"), os.Getenv("STARPATH_TEST_REDIS_URL")
	if db == "" || redis == "" {
		t.Skip("STARPATH_TEST_DATABASE_URL or STARPATH_TEST_REDIS_URL is not set")
	}
	return map[string]string{
		"STARPATH_DATABASE_URL": db,
		"STARPATH_REDIS_URL":    redis,
		"STARPATH_DATA_DIR":     t.TempDir(),
	}
}

// freshDatabase creates an empty database next to adminURL's and drops it after the test.
func freshDatabase(t *testing.T, adminURL string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	admin, err := pgx.Connect(ctx, adminURL)
	if err != nil {
		t.Fatal(err)
	}
	suffix := make([]byte, 6)
	_, _ = rand.Read(suffix)
	name := "starpath_pipeline_test_" + hex.EncodeToString(suffix)
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = admin.Exec(context.Background(), "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)")
		_ = admin.Close(context.Background())
	})
	u, err := url.Parse(adminURL)
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + name
	return u.String()
}

func TestLogLinesCarryTheCallersRequestID(t *testing.T) {
	r := pipeline(t, map[string]string{
		"STARPATH_DATABASE_URL": "postgres://starpath@127.0.0.1:1/starpath?sslmode=disable&connect_timeout=1",
		"STARPATH_REDIS_URL":    "redis://127.0.0.1:1/0",
		"STARPATH_REQUEST_ID":   "req_0123456789ab",
	}, "migrate", "up")
	if r.code == 0 {
		t.Fatal("migrate up without a database should fail")
	}
	lines := strings.Split(strings.TrimSpace(r.stderr), "\n")
	for _, l := range lines {
		if !strings.Contains(l, `"request_id":"req_0123456789ab"`) {
			t.Fatalf("a log line without the request ID: %s", l)
		}
	}
}
