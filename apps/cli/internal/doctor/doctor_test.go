package doctor

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/Bankole2000/starpath/apps/cli/internal/deploy"
	"github.com/Bankole2000/starpath/packages/contracts"
	"github.com/Bankole2000/starpath/packages/contracts/gen"
	"github.com/Bankole2000/starpath/packages/core/errs"
)

// fakeDocker answers docker commands; a nil entry means the command fails with that error.
type fakeDocker map[string]any

func (f fakeDocker) Run(_ context.Context, name string, args ...string) (string, error) {
	key := name + " " + strings.Join(args, " ")
	for prefix, v := range f {
		if strings.HasPrefix(key, prefix) {
			if err, ok := v.(error); ok {
				return "", err
			}
			return v.(string), nil
		}
	}
	return "", errors.New("unexpected command: " + key)
}

func healthyDocker() fakeDocker {
	return fakeDocker{
		"docker version":         "29.0.0",
		"docker compose version": "2.40.0",
		"docker info":            strconv.Itoa(16 << 30),
	}
}

const plenty = 500 << 30

func deployment(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if _, err := deploy.Init(deploy.InitOptions{Dir: dir}); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(dir, "starpath.yaml")
}

func doctor(t *testing.T, o Options) (Result, map[string]gen.DoctorCheck) {
	t.Helper()
	if o.FreeDisk == nil {
		o.FreeDisk = func(string) (uint64, error) { return plenty, nil }
	}
	if o.Getenv == nil {
		o.Getenv = func(string) string { return "" }
	}
	res := Run(context.Background(), o)
	b, _ := json.Marshal(res.Report)
	if err := contracts.ValidateJSON(contracts.SchemaDoctorReport, b); err != nil {
		t.Fatalf("report doesn't match doctor-report.v1.json: %v", err)
	}
	checks := map[string]gen.DoctorCheck{}
	for _, c := range res.Report.Checks {
		checks[c.Name] = c
		if (c.Status == statusFailed) && (c.Fix == nil || *c.Fix == "") {
			t.Errorf("failed check %s has no fix", c.Name)
		}
	}
	return res, checks
}

func TestEverythingInPlace(t *testing.T) {
	res, checks := doctor(t, Options{Runner: healthyDocker(), ConfigPath: deployment(t)})
	if res.Err != nil || !res.Report.Ok {
		t.Fatalf("err %v, report %+v", res.Err, res.Report)
	}
	for _, name := range []string{"docker", "compose", "memory", "config", "disk"} {
		if checks[name].Status != statusOK {
			t.Errorf("%s: %s", name, checks[name].Status)
		}
	}
}

// TC-002: Docker stopped → exit 3 with a fix.
func TestDockerStopped(t *testing.T) {
	docker := healthyDocker()
	docker["docker version"] = errors.New("Cannot connect to the Docker daemon at unix:///var/run/docker.sock.")
	res, checks := doctor(t, Options{Runner: docker, ConfigPath: deployment(t)})
	if !errs.Is(res.Err, gen.ErrDockerUnavailable) || errs.ExitCode(res.Err) != 3 {
		t.Fatalf("want DOCKER_UNAVAILABLE (exit 3), got %v", res.Err)
	}
	if checks["docker"].Status != statusFailed || !strings.Contains(*checks["docker"].Fix, "Start Docker") {
		t.Fatalf("docker check %+v", checks["docker"])
	}
	if checks["memory"].Status != statusSkipped {
		t.Errorf("memory should be skipped without Docker: %s", checks["memory"].Status)
	}
}

func TestDockerNotInstalled(t *testing.T) {
	docker := fakeDocker{"docker": exec.ErrNotFound}
	res, checks := doctor(t, Options{Runner: docker, ConfigPath: deployment(t)})
	if errs.ExitCode(res.Err) != 3 || !strings.Contains(*checks["docker"].Fix, "Install Docker") {
		t.Fatalf("err %v, docker %+v", res.Err, checks["docker"])
	}
}

func TestComposeV1IsNotEnough(t *testing.T) {
	docker := healthyDocker()
	docker["docker compose version"] = "1.29.2"
	res, checks := doctor(t, Options{Runner: docker, ConfigPath: deployment(t)})
	if !errs.Is(res.Err, gen.ErrComposeUnavailable) || errs.ExitCode(res.Err) != 3 || checks["compose"].Status != statusFailed {
		t.Fatalf("err %v, compose %+v", res.Err, checks["compose"])
	}
}

// TC-002: too little free disk → exit 1 with a fix.
func TestTooLittleDisk(t *testing.T) {
	res, checks := doctor(t, Options{
		Runner:     healthyDocker(),
		ConfigPath: deployment(t),
		FreeDisk:   func(string) (uint64, error) { return 2 << 30, nil },
	})
	if !errs.Is(res.Err, gen.ErrHostCheckFailed) || errs.ExitCode(res.Err) != 1 {
		t.Fatalf("want HOST_CHECK_FAILED (exit 1), got %v", res.Err)
	}
	if checks["disk"].Status != statusFailed || !strings.Contains(*checks["disk"].Fix, MinDiskGBVar) {
		t.Fatalf("disk %+v", checks["disk"])
	}
}

func TestMinimumsAreSettings(t *testing.T) {
	res, checks := doctor(t, Options{
		Runner:     healthyDocker(),
		ConfigPath: deployment(t),
		FreeDisk:   func(string) (uint64, error) { return 2 << 30, nil },
		Getenv: func(k string) string {
			return map[string]string{MinDiskGBVar: "1", MinMemoryGBVar: "32"}[k]
		},
	})
	if checks["disk"].Status != statusOK || checks["memory"].Status != statusFailed || errs.ExitCode(res.Err) != 1 {
		t.Fatalf("disk %s, memory %s, err %v", checks["disk"].Status, checks["memory"].Status, res.Err)
	}
}

// TC-002: a required port taken → exit 1 with a fix. M1's bundle publishes no host port, so
// the deployment here publishes one.
func TestRequiredPortTaken(t *testing.T) {
	cfg := deployment(t)
	l, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	port := l.Addr().(*net.TCPAddr).Port
	compose := "services:\n  gateway:\n    image: x\n    ports:\n      - \"127.0.0.1:" + strconv.Itoa(port) + ":8080\"\n      - \"9000\"\n"
	if err := os.WriteFile(filepath.Join(filepath.Dir(cfg), "compose.yaml"), []byte(compose), 0o600); err != nil {
		t.Fatal(err)
	}
	res, checks := doctor(t, Options{Runner: healthyDocker(), ConfigPath: cfg})
	name := "port-" + strconv.Itoa(port)
	if checks[name].Status != statusFailed || errs.ExitCode(res.Err) != 1 {
		t.Fatalf("%s: %+v, err %v", name, checks[name], res.Err)
	}
	if len(checks) != 6 {
		t.Errorf("a container-only port must not be checked: %v", checks)
	}
}

func TestM1BundlePublishesNoHostPorts(t *testing.T) {
	ports, err := PublishedPorts(t.TempDir())
	if err != nil || len(ports) != 0 {
		t.Fatalf("ports %v, err %v", ports, err)
	}
}

func TestMissingConfiguration(t *testing.T) {
	res, checks := doctor(t, Options{Runner: healthyDocker(), ConfigPath: filepath.Join(t.TempDir(), "starpath.yaml")})
	if checks["config"].Status != statusFailed || !strings.Contains(*checks["config"].Fix, "starpath init") || errs.ExitCode(res.Err) != 1 {
		t.Fatalf("config %+v, err %v", checks["config"], res.Err)
	}
}

func TestInvalidConfigurationNamesEachProblem(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), "starpath.yaml")
	if err := os.WriteFile(cfg, []byte("deployment:\n  name: Bad Name\nlogging:\n  level: loud\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, checks := doctor(t, Options{Runner: healthyDocker(), ConfigPath: cfg})
	d := *checks["config"].Detail
	if !strings.Contains(d, "/deployment/name") || !strings.Contains(d, "/logging/level") {
		t.Fatalf("detail %q", d)
	}
}

// Integration: the real Docker on this host (CI runners have one). Skipped without Docker.
func TestRealDocker(t *testing.T) {
	if _, err := exec.LookPath("docker"); err != nil {
		t.Skip("docker is not installed")
	}
	if _, err := (ExecRunner{}).Run(context.Background(), "docker", "version", "--format", "{{.Server.Version}}"); err != nil {
		t.Skip("the Docker daemon is not running")
	}
	_, checks := doctor(t, Options{ConfigPath: deployment(t)})
	for _, name := range []string{"docker", "compose"} {
		if checks[name].Status != statusOK {
			t.Errorf("%s: %+v", name, checks[name])
		}
	}
}
