// Package compose runs a deployment's Docker Compose bundle and its pipeline jobs in local
// bootstrap mode (docs/ROADMAP.md, M1 wave contract): the CLI never talks to PostGIS or
// Redis itself, only through `docker compose` and `pipeline` commands.
package compose

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/Bankole2000/starpath/packages/contracts/gen"
	"github.com/Bankole2000/starpath/packages/core/errs"
)

// Exec runs a program. Run returns *ExitError when the program ran and exited non-zero.
type Exec interface {
	Run(ctx context.Context, stdout, stderr io.Writer, name string, args ...string) error
}

// ExitError is a non-zero exit of a program that ran.
type ExitError struct{ Code int }

func (e *ExitError) Error() string { return "exit status " + strconv.Itoa(e.Code) }

// HostExec runs programs on the host.
type HostExec struct{}

func (HostExec) Run(ctx context.Context, stdout, stderr io.Writer, name string, args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...) //nolint:gosec // G204: fixed docker commands; arguments are flags and names the CLI validated
	cmd.Stdout, cmd.Stderr = stdout, stderr
	err := cmd.Run()
	var ee *exec.ExitError
	if errors.As(err, &ee) && ctx.Err() == nil {
		return &ExitError{Code: ee.ExitCode()}
	}
	return err
}

// PipelineLog is where pipeline jobs' logs are kept, relative to the deployment folder:
// jobs run with --rm, so their containers' logs are gone when they finish.
const PipelineLog = "logs/pipeline.log"

// Project is one deployment folder: compose.yaml, .env and secrets/ written by `starpath init`.
type Project struct {
	Dir  string
	Exec Exec
	// Progress receives Compose's own progress output (pulls, builds); nil discards it.
	Progress io.Writer
}

func (p *Project) base(args ...string) []string {
	return append([]string{"compose", "--project-directory", p.Dir, "-f", filepath.Join(p.Dir, "compose.yaml")}, args...)
}

// run runs `docker compose …`, returning stdout. Failures carry Compose's stderr, and a
// Docker that can't be reached is DOCKER_UNAVAILABLE.
func (p *Project) run(ctx context.Context, stdout io.Writer, args ...string) error {
	var stderr bytes.Buffer
	var errw io.Writer = &stderr
	if p.Progress != nil {
		errw = io.MultiWriter(&stderr, p.Progress)
	}
	err := p.Exec.Run(ctx, stdout, errw, "docker", p.base(args...)...)
	if err == nil {
		return nil
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return errs.From(ctxErr)
	}
	return dockerError(err, stderr.String())
}

func dockerError(err error, stderr string) error {
	msg := strings.TrimSpace(stderr)
	var ee *ExitError
	switch {
	case errors.Is(err, exec.ErrNotFound):
		return errs.Wrap(gen.ErrDockerUnavailable, err)
	case strings.Contains(msg, "Cannot connect to the Docker daemon"),
		strings.Contains(msg, "error during connect"),
		strings.Contains(msg, "docker daemon is not running"):
		return errs.Wrap(gen.ErrDockerUnavailable, errors.New(msg))
	case strings.Contains(msg, "is not a docker command"), strings.Contains(msg, "unknown command: docker compose"):
		return errs.Wrap(gen.ErrComposeUnavailable, errors.New(msg))
	case errors.As(err, &ee):
		return &commandError{msg: msg, code: ee.Code}
	default:
		return errs.Wrap(gen.ErrInternal, err)
	}
}

// commandError is a Compose command that failed for a reason other than Docker itself.
type commandError struct {
	msg  string
	code int
}

func (e *commandError) Error() string {
	if e.msg == "" {
		return fmt.Sprintf("docker compose failed (exit %d)", e.code)
	}
	return lastLines(e.msg, 5)
}

// Services lists the bundle's long-running services (those outside a profile).
func (p *Project) Services(ctx context.Context) ([]string, error) {
	var out bytes.Buffer
	if err := p.run(ctx, &out, "config", "--services"); err != nil {
		return nil, err
	}
	return strings.Fields(out.String()), nil
}

// Up starts the services in the background; with wait, until their health checks pass
// (Compose's own --wait). timeout 0 means no limit beyond ctx.
func (p *Project) Up(ctx context.Context, wait bool, timeout time.Duration, services ...string) error {
	args := []string{"up", "--detach"}
	if wait {
		args = append(args, "--wait")
		if timeout > 0 {
			args = append(args, "--wait-timeout", strconv.Itoa(max(1, int(timeout.Seconds()))))
		}
	}
	return p.run(ctx, io.Discard, append(args, services...)...)
}

// Down stops and removes the containers, and the named volumes too with volumes.
func (p *Project) Down(ctx context.Context, volumes bool) error {
	args := []string{"down"}
	if volumes {
		args = append(args, "--volumes")
	}
	return p.run(ctx, io.Discard, args...)
}

// Container is one service's container as `docker compose ps` reports it.
type Container struct {
	Service string `json:"Service"`
	State   string `json:"State"`
	Health  string `json:"Health"`
	Image   string `json:"Image"`
}

// PS lists the services' containers, stopped ones included.
func (p *Project) PS(ctx context.Context) ([]Container, error) {
	var out bytes.Buffer
	if err := p.run(ctx, &out, "ps", "--all", "--format", "json"); err != nil {
		return nil, err
	}
	return parsePS(out.Bytes())
}

// parsePS reads `ps --format json`: one object per line in current Compose versions, one
// array in older ones.
func parsePS(b []byte) ([]Container, error) {
	b = bytes.TrimSpace(b)
	if len(b) == 0 {
		return nil, nil
	}
	if b[0] == '[' {
		var list []Container
		if err := json.Unmarshal(b, &list); err != nil {
			return nil, errs.Wrap(gen.ErrInternal, err)
		}
		return list, nil
	}
	var list []Container
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var c Container
		if err := json.Unmarshal(line, &c); err != nil {
			return nil, errs.Wrap(gen.ErrInternal, err)
		}
		list = append(list, c)
	}
	return list, sc.Err()
}

// Logs writes a service's container logs to w.
func (p *Project) Logs(ctx context.Context, w io.Writer, service string, follow bool, since string, tail int) error {
	args := []string{"logs", "--no-log-prefix"}
	if follow {
		args = append(args, "--follow")
	}
	if since != "" {
		args = append(args, "--since", since)
	}
	if tail > 0 {
		args = append(args, "--tail", strconv.Itoa(tail))
	}
	err := p.run(ctx, w, append(args, service)...)
	if follow && errors.Is(ctx.Err(), context.Canceled) {
		return nil // Ctrl+C ends --follow normally
	}
	return err
}

// JobOptions change how a pipeline job runs.
type JobOptions struct {
	// NoDeps runs without starting or waiting for postgres and redis (for `health`, which
	// must report them as they are).
	NoDeps    bool
	RequestID string
	// Logs also receives the pipeline's JSON log lines as they arrive (progress); nil
	// keeps them only in the log file.
	Logs io.Writer
}

// Job is a finished pipeline command: its one JSON document and its exit code.
type Job struct {
	Stdout   []byte
	ExitCode int
}

// RunPipeline runs `pipeline <args> --json` as a one-off container. Its logs (stderr) are
// appended to PipelineLog. A pipeline that ran and failed is not an error here: the caller
// reads its exit code and its error body.
func (p *Project) RunPipeline(ctx context.Context, opts JobOptions, args ...string) (Job, error) {
	runArgs := []string{"run", "--rm", "--no-TTY"}
	if opts.NoDeps {
		runArgs = append(runArgs, "--no-deps")
	}
	if user := hostUser(); user != "" {
		// Run as the host user, who owns the bind-mounted data folder and the 0600 secret
		// files that `starpath init` wrote (Docker Desktop maps ownership itself).
		runArgs = append(runArgs, "--user", user)
	}
	if opts.RequestID != "" {
		runArgs = append(runArgs, "--env", "STARPATH_REQUEST_ID="+opts.RequestID)
	}
	runArgs = append(append(append(runArgs, "pipeline"), args...), "--json")

	logPath := filepath.Join(p.Dir, filepath.FromSlash(PipelineLog))
	if err := os.MkdirAll(filepath.Dir(logPath), 0o700); err != nil {
		return Job{}, errs.Wrap(gen.ErrInternal, err)
	}
	logFile, err := os.OpenFile(logPath, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600) //nolint:gosec // G304: the deployment's own log file
	if err != nil {
		return Job{}, errs.Wrap(gen.ErrInternal, err)
	}
	defer func() { _ = logFile.Close() }()

	var stdout bytes.Buffer
	tail := &tailBuffer{max: 8 << 10}
	err = p.Exec.Run(ctx, &stdout, &jsonLinesOnly{log: logFile, also: opts.Logs, rest: tail}, "docker", p.base(runArgs...)...)
	var ee *ExitError
	switch {
	case err == nil:
		return Job{Stdout: stdout.Bytes()}, nil
	case ctx.Err() != nil:
		return Job{}, errs.From(ctx.Err())
	case errors.As(err, &ee) && json.Valid(bytes.TrimSpace(stdout.Bytes())) && stdout.Len() > 0:
		return Job{Stdout: stdout.Bytes(), ExitCode: ee.Code}, nil
	default:
		// The pipeline never printed its document: Compose or the container failed.
		return Job{}, dockerError(err, tail.String())
	}
}

func hostUser() string {
	if runtime.GOOS == "windows" {
		return ""
	}
	uid, gid := os.Getuid(), os.Getgid()
	if uid < 0 || gid < 0 {
		return ""
	}
	return strconv.Itoa(uid) + ":" + strconv.Itoa(gid)
}

// jsonLinesOnly sends the pipeline's JSON log lines to the log file and anything else
// (Compose's own messages, a crash) to rest.
type jsonLinesOnly struct {
	log     io.Writer
	also    io.Writer // optional copy of the JSON lines
	rest    io.Writer
	partial []byte
}

func (w *jsonLinesOnly) Write(p []byte) (int, error) {
	w.partial = append(w.partial, p...)
	for {
		i := bytes.IndexByte(w.partial, '\n')
		if i < 0 {
			return len(p), nil
		}
		line := w.partial[:i+1]
		if bytes.HasPrefix(bytes.TrimSpace(line), []byte("{")) {
			if _, err := w.log.Write(line); err != nil {
				return len(p), err
			}
			if w.also != nil {
				_, _ = w.also.Write(line)
			}
		}
		_, _ = w.rest.Write(line)
		w.partial = w.partial[i+1:]
	}
}

// tailBuffer keeps the last max bytes written to it.
type tailBuffer struct {
	buf []byte
	max int
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.buf = append(t.buf, p...)
	if len(t.buf) > t.max {
		t.buf = t.buf[len(t.buf)-t.max:]
	}
	return len(p), nil
}

func (t *tailBuffer) String() string { return string(t.buf) }

func lastLines(s string, n int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}
