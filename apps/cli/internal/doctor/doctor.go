// Package doctor checks the host and a deployment's configuration before `starpath up`
// (docs/TECHNICAL.md, Modules: cli internal/doctor; docs/DESIGN.md, UI-002): Docker,
// Docker Compose v2, the ports the bundle publishes, free disk and memory against
// configurable minimums, and the configuration. Every problem comes with a fix.
package doctor

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/goccy/go-yaml"

	"github.com/Bankole2000/starpath/apps/cli/internal/bundle"
	"github.com/Bankole2000/starpath/apps/cli/internal/deploy"
	"github.com/Bankole2000/starpath/packages/contracts/gen"
	"github.com/Bankole2000/starpath/packages/core/config"
	"github.com/Bankole2000/starpath/packages/core/errs"
)

// Named settings with their defaults (AGENTS.md, Configurable TBDs).
const (
	MinDiskGBVar       = "STARPATH_DOCTOR_MIN_DISK_GB"
	MinMemoryGBVar     = "STARPATH_DOCTOR_MIN_MEMORY_GB"
	DefaultMinDiskGB   = 10.0 // a regional extract and its built artifacts
	DefaultMinMemoryGB = 4.0  // PostGIS, Redis and the pipeline
	DefaultCheckTimout = 15 * time.Second
)

// Runner runs an external command and returns its standard output.
type Runner interface {
	Run(ctx context.Context, name string, args ...string) (string, error)
}

// ExecRunner runs commands on the host.
type ExecRunner struct{}

func (ExecRunner) Run(ctx context.Context, name string, args ...string) (string, error) {
	out, err := exec.CommandContext(ctx, name, args...).Output() //nolint:gosec // doctor runs fixed docker commands, never user input
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) && len(ee.Stderr) > 0 {
			return string(out), fmt.Errorf("%s", strings.TrimSpace(string(ee.Stderr)))
		}
		return string(out), err
	}
	return strings.TrimSpace(string(out)), nil
}

// Options are doctor's inputs. Zero values mean the host and the defaults.
type Options struct {
	Runner       Runner
	ConfigPath   string              // starpath.yaml to check (default ./starpath.yaml)
	Getenv       func(string) string // for the minimums and configuration overrides
	FreeDisk     func(path string) (uint64, error)
	PortFree     func(address string) error
	CheckTimeout time.Duration
}

// Result is the report and the error that sets the exit code: nil when nothing failed,
// DOCKER_UNAVAILABLE or COMPOSE_UNAVAILABLE (exit 3) when Docker or Compose is the problem,
// otherwise HOST_CHECK_FAILED (exit 1).
type Result struct {
	Report gen.DoctorReport
	Err    error
}

const (
	statusOK      = gen.DoctorReportChecksElemStatusOk
	statusWarning = gen.DoctorReportChecksElemStatusWarning
	statusFailed  = gen.DoctorReportChecksElemStatusFailed
	statusSkipped = gen.DoctorReportChecksElemStatusSkipped
)

// Run runs every check.
func Run(ctx context.Context, o Options) Result {
	o = withDefaults(o)
	var checks []gen.DoctorCheck
	add := func(name string, status gen.DoctorReportChecksElemStatus, detail, fix string) {
		c := gen.DoctorCheck{Name: name, Status: status}
		if detail != "" {
			c.Detail = &detail
		}
		if fix != "" {
			c.Fix = &fix
		}
		checks = append(checks, c)
	}
	run := func(name string, args ...string) (string, error) {
		c, cancel := context.WithTimeout(ctx, o.CheckTimeout)
		defer cancel()
		return o.Runner.Run(c, name, args...)
	}

	// Docker and Compose.
	dockerOK := false
	if v, err := run("docker", "version", "--format", "{{.Server.Version}}"); err != nil {
		add("docker", statusFailed, oneLine(err), dockerFix(err))
	} else {
		dockerOK = true
		add("docker", statusOK, "Docker Engine "+v, "")
	}
	composeOK := false
	if v, err := run("docker", "compose", "version", "--short"); err != nil {
		add("compose", statusFailed, oneLine(err), "Install Docker Compose v2 (included in Docker Desktop; on Linux the docker-compose-plugin package).")
	} else if major(v) < 2 {
		add("compose", statusFailed, "Docker Compose "+v, "Install Docker Compose v2 or later; the standalone docker-compose v1 is not supported.")
	} else {
		composeOK = true
		add("compose", statusOK, "Docker Compose "+v, "")
	}

	// Memory available to containers.
	minMem := setting(o.Getenv, MinMemoryGBVar, DefaultMinMemoryGB)
	if !dockerOK {
		add("memory", statusSkipped, "Docker is not available.", "")
	} else if out, err := run("docker", "info", "--format", "{{.MemTotal}}"); err != nil {
		add("memory", statusWarning, "Could not read Docker's memory: "+oneLine(err), "")
	} else if b, perr := strconv.ParseUint(strings.TrimSpace(out), 10, 64); perr != nil {
		add("memory", statusWarning, "Could not read Docker's memory.", "")
	} else if gb(b) < minMem {
		add("memory", statusFailed, fmt.Sprintf("Docker has %.1f GB of memory (minimum %g GB).", gb(b), minMem),
			fmt.Sprintf("Give Docker more memory (Docker Desktop: Settings > Resources), or lower %s.", MinMemoryGBVar))
	} else {
		add("memory", statusOK, fmt.Sprintf("Docker has %.1f GB of memory (minimum %g GB).", gb(b), minMem), "")
	}

	// Configuration.
	deployDir, dataDir, bindAddress := filepath.Dir(o.ConfigPath), "", "127.0.0.1"
	loaded, err := config.Load(o.ConfigPath, o.Getenv)
	switch {
	case errs.Is(err, gen.ErrConfigNotFound):
		add("config", statusFailed, "No configuration at "+o.ConfigPath+".", "Run `starpath init` here, or pass --config <path to starpath.yaml>.")
	case err != nil:
		add("config", statusFailed, configProblems(err), "Run `starpath config validate` and fix each problem.")
	default:
		deployDir = filepath.Dir(loaded.Path)
		dataDir = deploy.ResolveDataDir(deployDir, loaded.Config.Deployment.DataDir)
		if loaded.Config.Network.BindAddress != "" {
			bindAddress = loaded.Config.Network.BindAddress
		}
		add("config", statusOK, loaded.Path, "")
	}

	// Free disk where the data goes (the nearest existing folder).
	minDisk := setting(o.Getenv, MinDiskGBVar, DefaultMinDiskGB)
	diskPath := existingAncestor(orDefault(dataDir, deployDir))
	if free, err := o.FreeDisk(diskPath); err != nil {
		add("disk", statusWarning, "Could not read free disk space in "+diskPath+": "+oneLine(err), "")
	} else if gb(free) < minDisk {
		add("disk", statusFailed, fmt.Sprintf("%.1f GB free in %s (minimum %g GB).", gb(free), diskPath, minDisk),
			fmt.Sprintf("Free up disk space, move deployment.dataDir to a larger disk, or lower %s.", MinDiskGBVar))
	} else {
		add("disk", statusOK, fmt.Sprintf("%.1f GB free in %s (minimum %g GB).", gb(free), diskPath, minDisk), "")
	}

	// Ports the bundle publishes on the host (none in M1; the gateway from M2).
	ports, err := PublishedPorts(deployDir)
	if err != nil {
		add("ports", statusWarning, "Could not read the published ports: "+oneLine(err), "")
	}
	for _, p := range ports {
		addr := net.JoinHostPort(bindAddress, strconv.Itoa(p))
		if err := o.PortFree(addr); err != nil {
			add(fmt.Sprintf("port-%d", p), statusFailed, addr+" is in use.",
				fmt.Sprintf("Stop the program using port %d (or the deployment already running), or change the port in compose.yaml.", p))
		} else {
			add(fmt.Sprintf("port-%d", p), statusOK, addr+" is free.", "")
		}
	}

	report := gen.DoctorReport{Ok: true, Checks: checks}
	var failed []string
	for _, c := range checks {
		if c.Status == statusFailed {
			report.Ok = false
			failed = append(failed, c.Name)
		}
	}
	res := Result{Report: report}
	switch {
	case !dockerOK:
		res.Err = errs.New(gen.ErrDockerUnavailable, errs.WithDetail("checks", failed))
	case !composeOK:
		res.Err = errs.New(gen.ErrComposeUnavailable, errs.WithDetail("checks", failed))
	case !report.Ok:
		res.Err = errs.New(gen.ErrHostCheckFailed, errs.WithDetail("checks", failed))
	}
	return res
}

// PublishedPorts lists the host ports the deployment's compose.yaml publishes (the
// embedded bundle's when the folder has none).
func PublishedPorts(deployDir string) ([]int, error) {
	data, err := os.ReadFile(filepath.Join(deployDir, deploy.ComposeFile)) //nolint:gosec // the user's deployment folder
	if errors.Is(err, fs.ErrNotExist) {
		data, err = fs.ReadFile(bundle.Files(), deploy.ComposeFile)
	}
	if err != nil {
		return nil, err
	}
	var doc struct {
		Services map[string]struct {
			Ports []any `yaml:"ports"`
		} `yaml:"services"`
	}
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	var ports []int
	for _, s := range doc.Services {
		for _, p := range s.Ports {
			if port, ok := hostPort(p); ok {
				ports = append(ports, port)
			}
		}
	}
	return ports, nil
}

// hostPort reads the host side of a short ("127.0.0.1:8080:80", "8080:80") or long
// ({published: 8080}) port entry. Container-only entries ("80") publish a random port.
func hostPort(p any) (int, bool) {
	switch v := p.(type) {
	case string:
		parts := strings.Split(strings.Split(v, "/")[0], ":")
		if len(parts) < 2 {
			return 0, false
		}
		n, err := strconv.Atoi(parts[len(parts)-2])
		return n, err == nil && n > 0
	case map[string]any:
		switch pub := v["published"].(type) {
		case string:
			n, err := strconv.Atoi(pub)
			return n, err == nil && n > 0
		case uint64:
			return int(pub), pub > 0 //nolint:gosec // port numbers fit in an int
		case int64:
			return int(pub), pub > 0
		}
	}
	return 0, false
}

func withDefaults(o Options) Options {
	if o.Runner == nil {
		o.Runner = ExecRunner{}
	}
	if o.Getenv == nil {
		o.Getenv = os.Getenv
	}
	if o.ConfigPath == "" {
		o.ConfigPath = config.FileName
	}
	if abs, err := filepath.Abs(o.ConfigPath); err == nil {
		o.ConfigPath = abs
	}
	if o.FreeDisk == nil {
		o.FreeDisk = freeDisk
	}
	if o.PortFree == nil {
		o.PortFree = portFree
	}
	if o.CheckTimeout <= 0 {
		o.CheckTimeout = DefaultCheckTimout
	}
	return o
}

func portFree(address string) error {
	l, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", address)
	if err != nil {
		return err
	}
	return l.Close()
}

func dockerFix(err error) string {
	if errors.Is(err, exec.ErrNotFound) {
		return "Install Docker (Docker Desktop on Windows and macOS, Docker Engine on Linux): https://docs.docker.com/get-docker/"
	}
	return "Start Docker Desktop, or the Docker service on Linux (sudo systemctl start docker), and check that your user may use it."
}

func configProblems(err error) string {
	problems := config.Problems(err)
	if len(problems) == 0 {
		return oneLine(err)
	}
	parts := make([]string, 0, len(problems))
	for _, p := range problems {
		parts = append(parts, p.Path+": "+p.Message)
	}
	return fmt.Sprintf("%d problem(s): %s", len(problems), strings.Join(parts, "; "))
}

func setting(getenv func(string) string, name string, def float64) float64 {
	if v, err := strconv.ParseFloat(getenv(name), 64); err == nil && v >= 0 {
		return v
	}
	return def
}

func major(version string) int {
	n, _ := strconv.Atoi(strings.SplitN(strings.TrimPrefix(strings.TrimSpace(version), "v"), ".", 2)[0])
	return n
}

func gb(bytes uint64) float64 { return float64(bytes) / (1 << 30) }

func existingAncestor(path string) string {
	for p := path; ; p = filepath.Dir(p) {
		if _, err := os.Stat(p); err == nil {
			return p
		}
		if filepath.Dir(p) == p {
			return p
		}
	}
}

func oneLine(err error) string {
	s := strings.TrimSpace(err.Error())
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	return s
}

func orDefault(s, def string) string {
	if s == "" {
		return def
	}
	return s
}
