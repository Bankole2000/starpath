package cli

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Bankole2000/starpath/apps/cli/internal/compose"
	"github.com/Bankole2000/starpath/apps/cli/internal/deploy"
	"github.com/Bankole2000/starpath/packages/contracts"
)

// fakeDocker answers the docker compose commands the lifecycle commands run.
type fakeDocker struct {
	mu       sync.Mutex
	calls    [][]string // arguments after "compose --project-directory D -f F"
	down     bool       // Docker unreachable
	ps       string
	upErr    bool
	logs     string
	pipeline map[string]fakeJob // by pipeline command, e.g. "health", "migrate", "data import"
}

type fakeJob struct {
	stdout, stderr string
	exit           int
}

func (f *fakeDocker) Run(_ context.Context, stdout, stderr io.Writer, name string, args ...string) error {
	if name != "docker" || len(args) < 5 || args[0] != "compose" {
		return errors.New("unexpected command " + name + " " + strings.Join(args, " "))
	}
	sub := args[5:]
	f.mu.Lock()
	f.calls = append(f.calls, sub)
	f.mu.Unlock()
	if f.down {
		_, _ = io.WriteString(stderr, "Cannot connect to the Docker daemon at unix:///var/run/docker.sock. Is the docker daemon running?\n")
		return &compose.ExitError{Code: 1}
	}
	switch sub[0] {
	case "config":
		_, _ = io.WriteString(stdout, "postgres\nredis\n")
	case "ps":
		_, _ = io.WriteString(stdout, f.ps)
	case "up":
		if f.upErr {
			_, _ = io.WriteString(stderr, "container starpath-postgres-1 is unhealthy\n")
			return &compose.ExitError{Code: 1}
		}
	case "logs":
		_, _ = io.WriteString(stdout, f.logs)
	case "run":
		i := slices.Index(sub, "pipeline")
		job, ok := f.pipeline[sub[i+1]]
		if i+2 < len(sub) {
			if j, ok2 := f.pipeline[sub[i+1]+" "+sub[i+2]]; ok2 { // e.g. "data import"
				job, ok = j, true
			}
		}
		if !ok {
			return errors.New("no fake job for " + sub[i+1])
		}
		_, _ = io.WriteString(stdout, job.stdout)
		_, _ = io.WriteString(stderr, job.stderr)
		if job.exit != 0 {
			return &compose.ExitError{Code: job.exit}
		}
	}
	return nil
}

func (f *fakeDocker) called(sub string) [][]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out [][]string
	for _, c := range f.calls {
		if c[0] == sub {
			out = append(out, c)
		}
	}
	return out
}

const (
	psHealthy = `{"Service":"postgres","State":"running","Health":"healthy","Image":"starpath-postgis:1.2.3"}
{"Service":"redis","State":"running","Health":"healthy","Image":"redis:8.8.6-alpine@sha256:f2a8"}
`
	psRedisStopped = `{"Service":"postgres","State":"running","Health":"healthy","Image":"starpath-postgis:1.2.3"}
{"Service":"redis","State":"exited","Health":"","Image":"redis:8.8.6-alpine@sha256:f2a8"}
`
	pipelineHealthy = `{"name":"pipeline","state":"running","health":"healthy","version":"1.2.3","checks":[{"name":"postgres","ok":true},{"name":"redis","ok":true}]}`
	pipelineNoRedis = `{"name":"pipeline","state":"running","health":"unhealthy","version":"1.2.3","checks":[{"name":"postgres","ok":true},{"name":"redis","ok":false,"detail":"connection refused"}]}`
	pipelineLogLine = `{"time":"%s","level":"INFO","msg":"checking health","service":"pipeline","version":"1.2.3","request_id":"req_0123456789ab"}`
)

func healthyDocker() *fakeDocker {
	return &fakeDocker{
		ps: psHealthy,
		pipeline: map[string]fakeJob{
			"health":  {stdout: pipelineHealthy, stderr: strings.Replace(pipelineLogLine, "%s", time.Now().UTC().Format(time.RFC3339Nano), 1) + "\n"},
			"migrate": {stdout: `{"applied":[{"version":1,"name":"initial_schema"}],"version":1}`},
		},
	}
}

// newDeployment writes a deployment with `starpath init` and returns its starpath.yaml.
func newDeployment(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if _, err := deploy.Init(deploy.InitOptions{Dir: dir, Name: "testdeploy", Version: "1.2.3"}); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(dir, "starpath.yaml")
}

func lifecycle(t *testing.T, docker *fakeDocker, args ...string) result {
	t.Helper()
	return runCLI(t, Env{Exec: docker}, nil, args...)
}

func statusDoc(t *testing.T, r result) map[string]any {
	t.Helper()
	doc := oneJSONDocument(t, r.stdout)
	if err := contracts.Validate(contracts.SchemaStatus, doc); err != nil {
		t.Fatalf("not a status.v1.json document: %v\n%s", err, r.stdout)
	}
	return doc.(map[string]any)
}

func service(doc map[string]any, name string) map[string]any {
	for _, s := range doc["services"].([]any) {
		if m := s.(map[string]any); m["name"] == name {
			return m
		}
	}
	return nil
}

// TC-005 (unit): status --json --non-interactive is one status.v1.json document.
func TestStatusHealthy(t *testing.T) {
	cfg := newDeployment(t)
	docker := healthyDocker()
	r := lifecycle(t, docker, "status", "--json", "--non-interactive", "--config", cfg)
	if r.code != 0 {
		t.Fatalf("exit %d\n%s\n%s", r.code, r.stdout, r.stderr)
	}
	doc := statusDoc(t, r)
	if doc["healthy"] != true || doc["deployment"] != "testdeploy" || len(doc["services"].([]any)) != 3 {
		t.Fatalf("status %v", doc)
	}
	if v := service(doc, "redis")["version"]; v != "8.8.6-alpine" {
		t.Errorf("redis version %v", v)
	}
	run := docker.called("run")[0]
	if !slices.Contains(run, "--no-deps") || !slices.Contains(run, "--rm") {
		t.Errorf("health should run as a one-off job without starting its dependencies: %v", run)
	}
	if runtime.GOOS != "windows" && !slices.Contains(run, "--user") {
		t.Errorf("on Linux and macOS the pipeline runs as the host user: %v", run)
	}
	if strings.TrimSpace(r.stderr) != "" {
		t.Errorf("nothing on stderr in --json mode, got %q", r.stderr)
	}
}

// TC-006 (unit): with Redis stopped, status shows the pipeline's failing Redis check and
// exits 4.
func TestStatusWithRedisStopped(t *testing.T) {
	cfg := newDeployment(t)
	docker := healthyDocker()
	docker.ps = psRedisStopped
	docker.pipeline["health"] = fakeJob{stdout: pipelineNoRedis, exit: 4}
	r := lifecycle(t, docker, "status", "--json", "--config", cfg)
	if r.code != 4 {
		t.Fatalf("exit %d, want 4\n%s", r.code, r.stdout)
	}
	doc := statusDoc(t, r)
	if doc["healthy"] != false || service(doc, "redis")["state"] != "exited" {
		t.Fatalf("status %v", doc)
	}
	var redisCheck map[string]any
	for _, c := range service(doc, "pipeline")["checks"].([]any) {
		if c.(map[string]any)["name"] == "redis" {
			redisCheck = c.(map[string]any)
		}
	}
	if redisCheck == nil || redisCheck["ok"] != false {
		t.Fatalf("the pipeline's redis check should fail: %v", service(doc, "pipeline"))
	}
}

func TestStatusHumanListsFailingChecks(t *testing.T) {
	cfg := newDeployment(t)
	docker := healthyDocker()
	docker.ps = psRedisStopped
	docker.pipeline["health"] = fakeJob{stdout: pipelineNoRedis, exit: 4}
	r := lifecycle(t, docker, "status", "--config", cfg)
	if r.code != 4 || !strings.Contains(r.stdout, "failing check redis: connection refused") || !strings.Contains(r.stdout, "is not healthy") {
		t.Fatalf("exit %d\n%s", r.code, r.stdout)
	}
}

func TestStatusWithDockerStopped(t *testing.T) {
	cfg := newDeployment(t)
	r := lifecycle(t, &fakeDocker{down: true}, "status", "--json", "--config", cfg)
	if r.code != 3 || errorCodeOf(t, r) != "DOCKER_UNAVAILABLE" {
		t.Fatalf("exit %d %s", r.code, r.stdout)
	}
}

func TestStatusWithoutADeployment(t *testing.T) {
	r := lifecycle(t, healthyDocker(), "status", "--json", "--config", filepath.Join(t.TempDir(), "starpath.yaml"))
	if r.code != 2 || errorCodeOf(t, r) != "CONFIG_NOT_FOUND" {
		t.Fatalf("exit %d %s", r.code, r.stdout)
	}
}

func TestUpStartsMigratesAndReportsStatus(t *testing.T) {
	cfg := newDeployment(t)
	docker := healthyDocker()
	r := lifecycle(t, docker, "up", "--json", "--config", cfg)
	if r.code != 0 {
		t.Fatalf("exit %d\n%s\n%s", r.code, r.stdout, r.stderr)
	}
	statusDoc(t, r)
	// PostGIS and Redis start first, then the migrations run, then every service starts
	// (the gateway needs the migrated schema), each up waiting for health.
	up := docker.called("up")
	if len(up) != 2 || !slices.Equal(up[0][len(up[0])-2:], []string{"postgres", "redis"}) || slices.Contains(up[1], "redis") {
		t.Fatalf("up calls %v", up)
	}
	for _, c := range up {
		if !slices.Contains(c, "--wait") || !slices.Contains(c, "--detach") {
			t.Fatalf("up call %v", c)
		}
	}
	var ups []int
	run := -1
	for i, c := range docker.calls {
		switch {
		case c[0] == "up":
			ups = append(ups, i)
		case c[0] == "run" && slices.Contains(c, "migrate") && run < 0:
			run = i
		}
	}
	if run < 0 || ups[0] > run || ups[1] < run {
		t.Fatalf("the migrations must run between starting the data services and the others: %v", docker.calls)
	}
	if run := docker.called("run")[0]; !slices.Contains(run, "migrate") || slices.Contains(run, "--no-deps") {
		t.Fatalf("migrate call %v", run)
	}
}

func TestUpNamesTheServiceThatFailedWithItsLogs(t *testing.T) {
	cfg := newDeployment(t)
	docker := healthyDocker()
	docker.upErr = true
	docker.ps = `{"Service":"postgres","State":"running","Health":"unhealthy","Image":"starpath-postgis:1.2.3"}` + "\n"
	docker.logs = "FATAL:  could not open data directory\nDETAIL:  permission denied\n"
	r := lifecycle(t, docker, "up", "--json", "--config", cfg)
	if r.code != 4 {
		t.Fatalf("exit %d, want 4\n%s", r.code, r.stdout)
	}
	body := oneJSONDocument(t, r.stdout).(map[string]any)["error"].(map[string]any)
	details := body["details"].(map[string]any)
	if details["service"] != "postgres" || len(details["logs"].([]any)) != 2 || !strings.Contains(body["hint"].(string), "starpath logs postgres") {
		t.Fatalf("error %v", body)
	}
	if len(docker.called("run")) != 0 {
		t.Fatal("migrations must not run when the services didn't start")
	}
}

func TestUpReportsAFailedMigration(t *testing.T) {
	cfg := newDeployment(t)
	docker := healthyDocker()
	docker.pipeline["migrate"] = fakeJob{
		stdout: `{"error":{"code":"MIGRATION_FAILED","message":"Migration 2 failed.","hint":"Fix it.","details":{"version":2}}}`,
		exit:   1,
	}
	r := lifecycle(t, docker, "up", "--json", "--config", cfg)
	if r.code != 1 || errorCodeOf(t, r) != "MIGRATION_FAILED" {
		t.Fatalf("exit %d %s", r.code, r.stdout)
	}
}

func TestUpHasNoDryRun(t *testing.T) {
	cfg := newDeployment(t)
	docker := healthyDocker()
	r := lifecycle(t, docker, "up", "--dry-run", "--json", "--config", cfg)
	if r.code != 2 || len(docker.calls) != 0 {
		t.Fatalf("exit %d, calls %v", r.code, docker.calls)
	}
}

// TC-004 (unit): pipeline jobs' JSON log lines are kept and shown by `logs pipeline`, with
// their request IDs; Compose's own messages are not.
func TestPipelineLogsAreKept(t *testing.T) {
	cfg := newDeployment(t)
	docker := healthyDocker()
	job := docker.pipeline["health"]
	job.stderr = " Container starpath-redis-1 Running\n" + job.stderr
	docker.pipeline["health"] = job
	if r := lifecycle(t, docker, "status", "--json", "--config", cfg); r.code != 0 {
		t.Fatalf("status: exit %d", r.code)
	}

	r := lifecycle(t, docker, "logs", "pipeline", "--since", "5m", "--json", "--config", cfg)
	if r.code != 0 {
		t.Fatalf("exit %d %s", r.code, r.stdout)
	}
	doc := oneJSONDocument(t, r.stdout)
	if err := contracts.Validate(contracts.SchemaLogs, doc); err != nil {
		t.Fatal(err)
	}
	lines := doc.(map[string]any)["lines"].([]any)
	if len(lines) != 1 || lines[0].(map[string]any)["request_id"] != "req_0123456789ab" {
		t.Fatalf("lines %v", lines)
	}
	if fi, err := os.Stat(filepath.Join(filepath.Dir(cfg), "logs", "pipeline.log")); err != nil || (runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600) {
		t.Fatalf("log file: %v %v", fi, err)
	}

	old := lifecycle(t, docker, "logs", "pipeline", "--since", time.Now().Add(time.Hour).UTC().Format(time.RFC3339), "--json", "--config", cfg)
	if lines := oneJSONDocument(t, old.stdout).(map[string]any)["lines"].([]any); len(lines) != 0 {
		t.Fatalf("--since in the future should show nothing: %v", lines)
	}
}

func TestLogsOfAComposeServiceAsJSON(t *testing.T) {
	cfg := newDeployment(t)
	docker := healthyDocker()
	docker.logs = "plain line\n{\"level\":\"info\",\"msg\":\"ready\"}\n"
	r := lifecycle(t, docker, "logs", "redis", "--since", "10m", "--json", "--config", cfg)
	if r.code != 0 {
		t.Fatalf("exit %d %s", r.code, r.stdout)
	}
	lines := oneJSONDocument(t, r.stdout).(map[string]any)["lines"].([]any)
	if len(lines) != 2 || lines[0].(map[string]any)["text"] != "plain line" || lines[1].(map[string]any)["msg"] != "ready" {
		t.Fatalf("lines %v", lines)
	}
	call := docker.called("logs")[0]
	if !slices.Contains(call, "--since") || call[len(call)-1] != "redis" {
		t.Fatalf("logs call %v", call)
	}
}

func TestLogsUsageErrors(t *testing.T) {
	cfg := newDeployment(t)
	for name, args := range map[string][]string{
		"unknown service":  {"logs", "nginx"},
		"follow with json": {"logs", "redis", "--follow", "--json"},
		"bad since":        {"logs", "redis", "--since", "yesterday"},
	} {
		t.Run(name, func(t *testing.T) {
			r := lifecycle(t, healthyDocker(), append(args, "--json", "--config", cfg)...)
			if r.code != 2 || errorCodeOf(t, r) != "USAGE_INVALID" {
				t.Fatalf("exit %d %s", r.code, r.stdout)
			}
		})
	}
}

func TestDownKeepsVolumes(t *testing.T) {
	cfg := newDeployment(t)
	docker := healthyDocker()
	r := lifecycle(t, docker, "down", "--json", "--config", cfg)
	if r.code != 0 {
		t.Fatalf("exit %d %s", r.code, r.stdout)
	}
	doc := oneJSONDocument(t, r.stdout)
	if err := contracts.Validate(contracts.SchemaDownResult, doc); err != nil || doc.(map[string]any)["volumesRemoved"] != false {
		t.Fatalf("%v %v", doc, err)
	}
	if call := docker.called("down"); len(call) != 1 || slices.Contains(call[0], "--volumes") {
		t.Fatalf("down calls %v", call)
	}
}

func TestDownVolumesNeedsConfirmation(t *testing.T) {
	cfg := newDeployment(t)
	docker := healthyDocker()
	r := lifecycle(t, docker, "down", "--volumes", "--non-interactive", "--json", "--config", cfg)
	if r.code != 2 || errorCodeOf(t, r) != "USAGE_INVALID" || len(docker.called("down")) != 0 {
		t.Fatalf("without --yes: exit %d, down calls %v", r.code, docker.called("down"))
	}
	r = lifecycle(t, docker, "down", "--volumes", "--yes", "--non-interactive", "--json", "--config", cfg)
	if r.code != 0 || oneJSONDocument(t, r.stdout).(map[string]any)["volumesRemoved"] != true {
		t.Fatalf("with --yes: exit %d %s", r.code, r.stdout)
	}
	if call := docker.called("down"); len(call) != 1 || !slices.Contains(call[0], "--volumes") {
		t.Fatalf("down calls %v", call)
	}
}

func TestDownVolumesPromptOnATerminal(t *testing.T) {
	cfg := newDeployment(t)
	for answer, wantDown := range map[string]bool{"testdeploy\n": true, "yes\n": false} {
		docker := healthyDocker()
		var out, errOut strings.Builder
		code := run(context.Background(), Env{
			Args: []string{"down", "--volumes", "--config", cfg}, Stdin: strings.NewReader(answer),
			Stdout: &out, Stderr: &errOut, StdinTTY: true, StdoutTTY: true, Exec: docker, Build: testBuild,
		}, nil)
		if got := len(docker.called("down")) == 1; got != wantDown {
			t.Fatalf("answer %q: down called %v (exit %d)", answer, got, code)
		}
		if !strings.Contains(errOut.String(), "Type the deployment name") {
			t.Fatalf("no prompt on stderr: %q", errOut.String())
		}
	}
}

func TestHostExecReportsExitCodesAndMissingPrograms(t *testing.T) {
	err := compose.HostExec{}.Run(context.Background(), io.Discard, io.Discard, "starpath-no-such-program")
	if !errors.Is(err, exec.ErrNotFound) {
		t.Fatalf("err %v", err)
	}
}

func errorCodeOf(t *testing.T, r result) string {
	t.Helper()
	doc := oneJSONDocument(t, r.stdout)
	if err := contracts.Validate(contracts.SchemaError, doc); err != nil {
		t.Fatalf("not an error body: %v\n%s", err, r.stdout)
	}
	return doc.(map[string]any)["error"].(map[string]any)["code"].(string)
}
