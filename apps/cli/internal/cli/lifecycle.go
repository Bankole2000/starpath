package cli

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/Bankole2000/starpath/apps/cli/internal/compose"
	"github.com/Bankole2000/starpath/apps/cli/internal/deploy"
	"github.com/Bankole2000/starpath/packages/contracts/gen"
	"github.com/Bankole2000/starpath/packages/core/config"
	"github.com/Bankole2000/starpath/packages/core/errs"
)

// Named settings (AGENTS.md, Configurable TBDs).
const (
	// UpTimeoutVar bounds `up --wait` when --timeout is not given.
	UpTimeoutVar     = "STARPATH_UP_TIMEOUT"
	DefaultUpTimeout = 10 * time.Minute
	// failureLogLines is how many log lines `up` shows of a service that didn't start.
	failureLogLines = 20
	// pipelineService is the pipeline's name in the bundle; it runs as one-off jobs.
	pipelineService = "pipeline"
)

// deployment is the local deployment the commands act on: the folder of starpath.yaml.
type deployment struct {
	name    string
	config  gen.Config
	project *compose.Project
}

func (a *App) loadDeployment() (*deployment, error) {
	loaded, err := config.Load(a.configPath(), a.Env.Getenv)
	if err != nil {
		return nil, err
	}
	dir := filepath.Dir(loaded.Path)
	if _, err := os.Stat(filepath.Join(dir, "compose.yaml")); err != nil {
		return nil, errs.New(gen.ErrConfigNotFound,
			errs.WithMessage("%s has no compose.yaml beside it.", loaded.Path),
			errs.WithHint("Run `starpath init --force` in that folder to write the deployment bundle again (secrets are kept)."))
	}
	// The data volume bind-mounts this folder; Docker fails to start without it.
	if err := os.MkdirAll(deploy.ResolveDataDir(dir, loaded.Config.Deployment.DataDir), 0o750); err != nil {
		return nil, errs.Wrap(gen.ErrInternal, err)
	}
	ex := a.Env.Exec
	if ex == nil {
		ex = compose.HostExec{}
	}
	return &deployment{
		name:    loaded.Config.Deployment.Name,
		config:  loaded.Config,
		project: &compose.Project{Dir: dir, Exec: ex},
	}, nil
}

func rejectDryRun(a *App, cmd string) error {
	if a.Globals.DryRun {
		return errs.New(gen.ErrUsageInvalid,
			errs.WithMessage("`starpath %s` has no dry run.", cmd),
			errs.WithHint("Leave out --dry-run."))
	}
	return nil
}

func newRequestID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return "req_" + hex.EncodeToString(b)
}

// ---------- up ----------

// dataServices are the services `up` starts before the migrations; the others need them.
var dataServices = []string{"postgres", "redis"}

func newUpCmd(app *App) *cobra.Command {
	wait := true
	cmd := &cobra.Command{
		Use:   "up",
		Short: "Start the deployment, apply migrations and wait until every service is healthy",
		Long: "Bring the deployment's " + deploy.EnvFile + " up to date with " + deploy.ConfigFile + " (its other settings are kept),\n" +
			"start PostGIS and Redis with Docker Compose, apply database migrations with the pipeline,\n" +
			"then start the gateway and the mcp service, and wait until every health check passes.\n" +
			"Prints the deployment's status.\n" +
			"With --wait (the default) it stops at the first service that doesn't become healthy and shows\n" +
			"its last log lines. --timeout bounds the wait (default " + UpTimeoutVar + " or " + DefaultUpTimeout.String() + ").",
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := rejectDryRun(app, "up"); err != nil {
				return err
			}
			return app.up(cmd.Context(), wait)
		},
	}
	cmd.Flags().BoolVar(&wait, "wait", true, "wait for every service's health check to pass")
	return cmd
}

func (a *App) up(ctx context.Context, wait bool) error {
	d, err := a.loadDeployment()
	if err != nil {
		return err
	}
	// Deployments made before M2 have no operator credential; the gateway needs one.
	written, err := deploy.EnsureOperatorToken(d.project.Dir)
	if err != nil {
		return err
	}
	for _, p := range written {
		a.Out.Infof("Wrote %s (mode 0600).", p)
	}
	// Compose reads the published address, port and images from the env file, so it follows
	// starpath.yaml (edited since init, or from before M2); its other settings are kept.
	changed, err := deploy.SyncEnv(d.project.Dir, d.config, a.Env.Build.Version)
	if err != nil {
		return err
	}
	if changed {
		a.Out.Infof("Updated %s from %s.", deploy.EnvFile, deploy.ConfigFile)
	}
	timeout, err := a.upTimeout(ctx)
	if err != nil {
		return err
	}
	if a.Globals.Verbose {
		d.project.Progress = a.Env.Stderr
	}
	// The database and Redis first: the gateway needs the migrated schema when it starts
	// (its bootstrap operator credential), so the other services start after the migrations.
	start := time.Now()
	a.Out.Infof("Starting deployment %q…", d.name)
	if err := d.project.Up(ctx, wait, timeout, dataServices...); err != nil {
		return a.upFailed(ctx, d, err)
	}
	a.Out.Infof("Applying database migrations…")
	job, err := d.project.RunPipeline(ctx, compose.JobOptions{RequestID: newRequestID()}, "migrate", "up")
	if err != nil {
		return err
	}
	if job.ExitCode != 0 {
		return pipelineError(job)
	}
	var migrated gen.MigrationResult
	if err := json.Unmarshal(job.Stdout, &migrated); err == nil {
		a.Out.Infof("Schema version %d (%d migrations applied).", migrated.Version, len(migrated.Applied))
	}
	a.Out.Infof("Starting the gateway and the mcp service…")
	if err := d.project.Up(ctx, wait, max(time.Second, timeout-time.Since(start))); err != nil {
		return a.upFailed(ctx, d, err)
	}
	status, err := a.collectStatus(ctx, d)
	if err != nil {
		return err
	}
	if err := a.Out.Result(status, func(w io.Writer) error { return writeStatus(a.Out, w, status) }); err != nil {
		return err
	}
	if wait && !status.Healthy {
		return errs.New(gen.ErrServiceUnhealthy, errs.WithHint("Run `starpath status` and `starpath logs <service>`."))
	}
	return nil
}

// upTimeout is what's left of --timeout, or STARPATH_UP_TIMEOUT, or the default.
func (a *App) upTimeout(ctx context.Context) (time.Duration, error) {
	if dl, ok := ctx.Deadline(); ok {
		return time.Until(dl), nil
	}
	if v := a.Env.Getenv(UpTimeoutVar); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d <= 0 {
			return 0, errs.New(gen.ErrConfigInvalid,
				errs.WithMessage("%s must be a positive duration such as 5m.", UpTimeoutVar))
		}
		return d, nil
	}
	return DefaultUpTimeout, nil
}

// upFailed names the first service that isn't running and healthy, with its last log lines.
func (a *App) upFailed(ctx context.Context, d *deployment, cause error) error {
	var e *errs.Error
	if errors.As(cause, &e) && e.Code != gen.ErrTimeout {
		return cause // Docker or Compose unavailable, interrupted
	}
	// A fresh context: ctx may have ended with the wait.
	ictx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	containers, _ := d.project.PS(ictx)
	services, _ := d.project.Services(ictx)
	failed := ""
	for _, svc := range services {
		c, ok := findContainer(containers, svc)
		if !ok || c.State != "running" || c.Health == "unhealthy" || c.Health == "starting" {
			failed = svc
			break
		}
	}
	code := gen.ErrServiceUnhealthy
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		code = gen.ErrTimeout
	}
	if failed == "" {
		return errs.Wrap(code, cause, errs.WithMessage("Docker Compose could not start the deployment: %s", cause.Error()))
	}
	var logs bytes.Buffer
	_ = d.project.Logs(ictx, &logs, failed, false, "", failureLogLines)
	lines := strings.Split(strings.TrimRight(logs.String(), "\n"), "\n")
	if !a.Out.JSON() {
		a.Out.Warnf("Last %d log lines of %s:", failureLogLines, failed)
		for _, l := range lines {
			_, _ = fmt.Fprintln(a.Env.Stderr, "  "+l)
		}
	}
	return errs.Wrap(code, cause,
		errs.WithMessage("%s did not become healthy.", failed),
		errs.WithHint(fmt.Sprintf("See `starpath logs %s`, fix the cause and run `starpath up` again.", failed)),
		errs.WithDetail("service", failed),
		errs.WithDetail("logs", lines))
}

// pipelineError turns a failed pipeline job's error body into the CLI's error.
func pipelineError(job compose.Job) error {
	var body gen.ErrorBody
	if err := json.Unmarshal(job.Stdout, &body); err != nil || body.Error.Code == "" {
		return errs.New(gen.ErrInternal, errs.WithMessage("The pipeline failed (exit %d) without an error body.", job.ExitCode))
	}
	code := gen.ErrorCode(body.Error.Code)
	if _, known := gen.Errors[code]; !known {
		code = gen.ErrInternal
	}
	opts := []errs.Option{errs.WithMessage("%s", body.Error.Message)}
	if body.Error.Hint != nil {
		opts = append(opts, errs.WithHint(*body.Error.Hint))
	}
	for k, v := range body.Error.Details {
		opts = append(opts, errs.WithDetail(k, v))
	}
	return errs.New(code, opts...)
}

// ---------- status ----------

func newStatusCmd(app *App) *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Show each service's state, health, version and checks; exit 4 when anything is unhealthy",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := rejectDryRun(app, "status"); err != nil {
				return err
			}
			d, err := app.loadDeployment()
			if err != nil {
				return err
			}
			status, err := app.collectStatus(cmd.Context(), d)
			if err != nil {
				return err
			}
			if err := app.Out.Result(status, func(w io.Writer) error { return writeStatus(app.Out, w, status) }); err != nil {
				return err
			}
			if !status.Healthy {
				// The status above is the one document; the error only sets the exit code.
				return errs.New(gen.ErrServiceUnhealthy, errs.WithHint("Run `starpath logs <service>` for the unhealthy services."))
			}
			return nil
		},
	}
}

var (
	knownStates = []gen.ServiceState{"created", "running", "restarting", "paused", "exited", "dead", "removing", "missing"}
	knownHealth = []gen.ServiceHealth{"healthy", "unhealthy", "starting", "unknown"}
)

func (a *App) collectStatus(ctx context.Context, d *deployment) (gen.Status, error) {
	services, err := d.project.Services(ctx)
	if err != nil {
		return gen.Status{}, err
	}
	containers, err := d.project.PS(ctx)
	if err != nil {
		return gen.Status{}, err
	}
	st := gen.Status{Deployment: d.name, Healthy: true, Services: []gen.ServiceStatus{}}
	for _, svc := range services {
		s := gen.ServiceStatus{Name: svc, State: "missing", Health: "unknown", Checks: []gen.HealthCheck{}}
		if c, ok := findContainer(containers, svc); ok {
			if slices.Contains(knownStates, gen.ServiceState(c.State)) {
				s.State = gen.ServiceState(c.State)
			}
			if slices.Contains(knownHealth, gen.ServiceHealth(c.Health)) {
				s.Health = gen.ServiceHealth(c.Health)
			}
			if v := imageVersion(c.Image); v != "" {
				s.Version = &v
			}
		}
		if s.State != "running" || (s.Health != "healthy" && s.Health != "unknown") {
			st.Healthy = false
		}
		st.Services = append(st.Services, s)
	}

	p := a.pipelineStatus(ctx, d)
	if p.Health != "healthy" {
		st.Healthy = false
	}
	st.Services = append(st.Services, p)
	return st, nil
}

// pipelineStatus runs `pipeline health` without starting its dependencies, so it reports
// them as they are.
func (a *App) pipelineStatus(ctx context.Context, d *deployment) gen.ServiceStatus {
	failed := func(detail string) gen.ServiceStatus {
		return gen.ServiceStatus{Name: pipelineService, State: "missing", Health: "unhealthy",
			Checks: []gen.HealthCheck{{Name: "run", Ok: false, Detail: &detail}}}
	}
	job, err := d.project.RunPipeline(ctx, compose.JobOptions{NoDeps: true, RequestID: newRequestID()}, "health")
	if err != nil {
		return failed("the pipeline could not run: " + errs.From(err).Message)
	}
	var s gen.ServiceStatus
	if job.ExitCode != 0 && job.ExitCode != errs.ExitCode(errs.New(gen.ErrServiceUnhealthy)) {
		return failed("the pipeline failed: " + pipelineError(job).Error())
	}
	if err := json.Unmarshal(job.Stdout, &s); err != nil || s.Name == "" {
		return failed("the pipeline's health output is not a service status")
	}
	if s.Checks == nil {
		s.Checks = []gen.HealthCheck{}
	}
	return s
}

func findContainer(cs []compose.Container, service string) (compose.Container, bool) {
	for _, c := range cs {
		if c.Service == service {
			return c, true
		}
	}
	return compose.Container{}, false
}

// imageVersion is an image reference's tag: "redis:8.8.6-alpine@sha256:…" → "8.8.6-alpine".
func imageVersion(image string) string {
	image, _, _ = strings.Cut(image, "@")
	if i := strings.LastIndex(image, ":"); i >= 0 && !strings.Contains(image[i:], "/") {
		return image[i+1:]
	}
	return ""
}

func writeStatus(o *Output, w io.Writer, st gen.Status) error {
	var b strings.Builder
	fmt.Fprintf(&b, "%-10s %-10s %-10s %s\n", "SERVICE", "STATE", "HEALTH", "VERSION")
	for _, s := range st.Services {
		version := "-"
		if s.Version != nil {
			version = *s.Version
		}
		state := StateOK
		if s.State != "running" || (s.Health != "healthy" && s.Health != "unknown") {
			state = StateFailed
		}
		line := fmt.Sprintf("%-10s %-10s %-10s %s", s.Name, s.State, s.Health, version)
		b.WriteString(o.Paint(state, line) + "\n")
		for _, c := range s.Checks {
			if c.Ok {
				continue
			}
			detail := ""
			if c.Detail != nil {
				detail = ": " + *c.Detail
			}
			fmt.Fprintf(&b, "  failing check %s%s\n", c.Name, detail)
		}
	}
	if st.Healthy {
		fmt.Fprintf(&b, "Deployment %q is healthy.\n", st.Deployment)
	} else {
		fmt.Fprintf(&b, "Deployment %q is not healthy.\n", st.Deployment)
	}
	_, err := io.WriteString(w, b.String())
	return err
}

// ---------- logs ----------

func newLogsCmd(app *App) *cobra.Command {
	var follow bool
	var since string
	var tail int
	cmd := &cobra.Command{
		Use:   "logs <service>",
		Short: "Show a service's structured logs (postgres, redis, gateway, mcp or pipeline)",
		Long: "Show a service's logs. The pipeline's JSON log lines are kept in logs/pipeline.log in the\n" +
			"deployment folder, since its jobs' containers are removed when they finish.\n" +
			"--since takes a duration (10m) or a timestamp (2026-12-11T09:30:00Z). With --json (not with\n" +
			"--follow) the lines are one document; JSON lines are kept as objects.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := rejectDryRun(app, "logs"); err != nil {
				return err
			}
			return app.logs(cmd.Context(), args[0], follow, since, tail)
		},
	}
	cmd.Flags().BoolVarP(&follow, "follow", "f", false, "keep printing new lines until interrupted")
	cmd.Flags().StringVar(&since, "since", "", "only lines newer than this duration or timestamp")
	cmd.Flags().IntVar(&tail, "tail", 0, "only the last N lines (0: all)")
	return cmd
}

func (a *App) logs(ctx context.Context, service string, follow bool, since string, tail int) error {
	if follow && a.Out.JSON() {
		return errs.New(gen.ErrUsageInvalid,
			errs.WithMessage("--follow can't be used with --json, which prints one document."),
			errs.WithHint("Leave out --follow, or --json to stream the lines."))
	}
	if tail < 0 {
		return errs.New(gen.ErrUsageInvalid, errs.WithMessage("--tail must not be negative."))
	}
	cutoff, err := parseSince(since, time.Now())
	if err != nil {
		return err
	}
	d, err := a.loadDeployment()
	if err != nil {
		return err
	}
	services, err := d.project.Services(ctx)
	if err != nil {
		return err
	}
	services = append(services, pipelineService)
	if !slices.Contains(services, service) {
		return errs.New(gen.ErrUsageInvalid,
			errs.WithMessage("%q is not a service of this deployment.", service),
			errs.WithHint("Services: "+strings.Join(services, ", ")+"."),
			errs.WithDetail("service", service))
	}

	out := a.Env.Stdout
	var buf bytes.Buffer
	if a.Out.JSON() {
		out = &buf
	}
	if service == pipelineService {
		err = followFile(ctx, out, filepath.Join(d.project.Dir, filepath.FromSlash(compose.PipelineLog)), cutoff, tail, follow)
	} else {
		err = d.project.Logs(ctx, out, service, follow, since, tail)
	}
	if err != nil {
		return err
	}
	if !a.Out.JSON() {
		return nil
	}
	doc := gen.Logs{Service: service, Lines: []gen.LogsLinesElem{}}
	sc := bufio.NewScanner(&buf)
	sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
	for sc.Scan() {
		line := strings.TrimRight(sc.Text(), "\r")
		if line == "" {
			continue
		}
		var obj map[string]any
		if json.Unmarshal([]byte(line), &obj) != nil {
			obj = map[string]any{"text": line}
		}
		doc.Lines = append(doc.Lines, obj)
	}
	return a.Out.Result(doc, nil)
}

// parseSince reads --since: "" (no limit), a duration before now, or an RFC 3339 time.
func parseSince(since string, now time.Time) (time.Time, error) {
	if since == "" {
		return time.Time{}, nil
	}
	if d, err := time.ParseDuration(since); err == nil && d >= 0 {
		return now.Add(-d), nil
	}
	if t, err := time.Parse(time.RFC3339, since); err == nil {
		return t, nil
	}
	return time.Time{}, errs.New(gen.ErrUsageInvalid,
		errs.WithMessage("--since %q is not a duration (10m) or a timestamp (2026-12-11T09:30:00Z).", since))
}

// followFile prints the pipeline log's lines newer than cutoff (the last tail of them when
// tail > 0), then with follow keeps printing new lines until ctx ends.
func followFile(ctx context.Context, w io.Writer, path string, cutoff time.Time, tail int, follow bool) error {
	f, err := os.Open(path) //nolint:gosec // G304: the deployment's own log file
	if errors.Is(err, os.ErrNotExist) {
		if !follow {
			return nil // no pipeline job has run yet
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return errs.Wrap(gen.ErrInternal, err)
		}
		f, err = os.OpenFile(path, os.O_RDONLY|os.O_CREATE, 0o600) //nolint:gosec // G304: see above
	}
	if err != nil {
		return errs.Wrap(gen.ErrInternal, err)
	}
	defer func() { _ = f.Close() }()

	r := bufio.NewReader(f)
	var kept []string
	var partial string
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			partial = line
			break
		}
		if newer(line, cutoff) {
			kept = append(kept, line)
			if tail > 0 && len(kept) > tail {
				kept = kept[1:]
			}
		}
	}
	for _, l := range kept {
		if _, err := io.WriteString(w, l); err != nil {
			return err
		}
	}
	if !follow {
		return nil
	}
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	for {
		for {
			line, err := r.ReadString('\n')
			partial += line
			if err != nil {
				break
			}
			if _, werr := io.WriteString(w, partial); werr != nil {
				return werr
			}
			partial = ""
		}
		select {
		case <-ctx.Done():
			if errors.Is(ctx.Err(), context.Canceled) {
				return nil // Ctrl+C ends --follow normally
			}
			return errs.From(ctx.Err())
		case <-ticker.C:
		}
	}
}

// newer reports whether a JSON log line's "time" is at or after cutoff. Lines without a
// readable time are kept.
func newer(line string, cutoff time.Time) bool {
	if cutoff.IsZero() {
		return true
	}
	var rec struct {
		Time time.Time `json:"time"`
	}
	if json.Unmarshal([]byte(line), &rec) != nil || rec.Time.IsZero() {
		return true
	}
	return !rec.Time.Before(cutoff)
}

// ---------- down ----------

func newDownCmd(app *App) *cobra.Command {
	var volumes, yes bool
	cmd := &cobra.Command{
		Use:   "down",
		Short: "Stop the deployment; its data is kept unless --volumes is given and confirmed",
		Long: "Stop and remove the deployment's containers. The database and Redis volumes are kept.\n" +
			"--volumes also deletes them, with every imported dataset version record: it asks for\n" +
			"confirmation, or needs --yes when it can't ask (--non-interactive, --json, no terminal).\n" +
			"The data folder (dataset files) is never deleted.",
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := rejectDryRun(app, "down"); err != nil {
				return err
			}
			d, err := app.loadDeployment()
			if err != nil {
				return err
			}
			if volumes && !yes {
				if !app.CanPrompt() {
					return errs.New(gen.ErrUsageInvalid,
						errs.WithMessage("`down --volumes` deletes the database and Redis volumes and needs confirmation."),
						errs.WithHint("Add --yes to confirm, or run it in a terminal without --non-interactive."))
				}
				if !app.confirm(fmt.Sprintf("Delete the database and Redis volumes of %q? Type the deployment name to confirm: ", d.name), d.name) {
					return errs.New(gen.ErrInterrupted, errs.WithMessage("Cancelled: nothing was stopped or deleted."))
				}
			}
			app.Out.Infof("Stopping deployment %q…", d.name)
			if err := d.project.Down(cmd.Context(), volumes); err != nil {
				return err
			}
			res := gen.DownResult{Deployment: d.name, VolumesRemoved: volumes}
			return app.Out.Result(res, func(w io.Writer) error {
				msg := fmt.Sprintf("Deployment %q is stopped; its volumes are kept.\n", d.name)
				if volumes {
					msg = fmt.Sprintf("Deployment %q is stopped and its volumes are deleted.\n", d.name)
				}
				_, err := io.WriteString(w, msg)
				return err
			})
		},
	}
	cmd.Flags().BoolVar(&volumes, "volumes", false, "also delete the database and Redis volumes")
	cmd.Flags().BoolVar(&yes, "yes", false, "confirm --volumes without asking")
	return cmd
}

// confirm asks on stderr and reads one line from stdin; it is true when the line is want.
func (a *App) confirm(question, want string) bool {
	_, _ = io.WriteString(a.Env.Stderr, question)
	line, _ := bufio.NewReader(a.Env.Stdin).ReadString('\n')
	return strings.TrimSpace(line) == want
}
