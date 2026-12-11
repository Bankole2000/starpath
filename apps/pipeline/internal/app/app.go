// Package app is the pipeline worker's command line: `pipeline migrate up`, `health` and
// `data import|versions|validate` (docs/ROADMAP.md, M1 wave contract). Every command prints
// exactly one JSON document on stdout, its result or the error body, and logs JSON on stderr.
package app

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"

	"github.com/spf13/cobra"

	"github.com/Bankole2000/starpath/apps/pipeline/internal/dataset"
	"github.com/Bankole2000/starpath/packages/contracts/gen"
	"github.com/Bankole2000/starpath/packages/core/errs"
	"github.com/Bankole2000/starpath/packages/core/health"
	corelog "github.com/Bankole2000/starpath/packages/core/log"
	"github.com/Bankole2000/starpath/packages/core/store"
)

// ServiceName is the pipeline's name in status output and logs.
const ServiceName = "pipeline"

// Env is what a run uses. main fills it from the process; tests replace it.
type Env struct {
	Args    []string
	Stdout  io.Writer
	Stderr  io.Writer
	Getenv  func(string) string
	Version string
	// Inspect reads PBF files; nil runs this executable's `data inspect` in a child process
	// (dataset.Isolated). Tests set dataset.Inspect.
	Inspect dataset.Inspector
}

type runner struct {
	env      Env
	settings Settings
	redactor *corelog.Redactor
	log      *slog.Logger
	wrote    bool
	ctx      context.Context // carries the request ID into every log line, the last one too
}

// Run executes the command line and returns the process exit code.
func Run(ctx context.Context, env Env) int {
	if env.Version == "" {
		env.Version = "dev"
	}
	r := &runner{env: env, redactor: &corelog.Redactor{}}
	r.log = corelog.New(env.Stderr, corelog.Options{Service: ServiceName, Version: env.Version, Redactor: r.redactor, CoordinateDecimals: -1})

	// The CLI passes its request ID, so one operation's log lines can be found together.
	if id := env.Getenv("STARPATH_REQUEST_ID"); id != "" {
		ctx = corelog.WithRequestID(ctx, id)
	}
	r.ctx = ctx
	root := r.commands()
	root.SetArgs(env.Args)
	root.SetOut(env.Stderr) // help and usage are diagnostics; stdout is for the one document
	root.SetErr(env.Stderr)
	_, err := root.ExecuteContextC(ctx)
	if err == nil {
		return 0
	}
	var e *errs.Error
	if !errors.As(err, &e) {
		// Not from a command (they return *errs.Error): cobra couldn't parse the command line.
		err = errs.Wrap(gen.ErrUsageInvalid, err, errs.WithMessage("%s", err.Error()),
			errs.WithHint("Run `pipeline --help` to see the commands."))
	}
	return r.fail(err)
}

func (r *runner) commands() *cobra.Command {
	root := &cobra.Command{
		Use:           "pipeline",
		Short:         "Starpath dataset pipeline worker",
		Version:       r.env.Version,
		SilenceErrors: true,
		SilenceUsage:  true,
		CompletionOptions: cobra.CompletionOptions{
			DisableDefaultCmd: true,
		},
	}
	// Output is always JSON; --json is accepted so callers can say so explicitly.
	root.PersistentFlags().Bool("json", true, "print the result as one JSON document (always on)")
	root.PersistentPreRunE = func(cmd *cobra.Command, _ []string) error {
		if cmd.Annotations[annotationNoSettings] == "true" {
			return nil
		}
		s, err := LoadSettings(r.env.Getenv)
		r.redactor.Add(s.DatabasePassword, s.RedisPassword)
		if err != nil {
			return err
		}
		r.settings = s
		r.log = corelog.New(r.env.Stderr, corelog.Options{Service: ServiceName, Version: r.env.Version, Level: s.LogLevel, Redactor: r.redactor, CoordinateDecimals: -1})
		return nil
	}

	migrate := &cobra.Command{Use: "migrate", Short: "Database migrations", Args: cobra.NoArgs}
	migrate.AddCommand(&cobra.Command{
		Use:   "up",
		Short: "Apply every pending migration and print the schema version",
		Args:  cobra.NoArgs,
		RunE:  func(cmd *cobra.Command, _ []string) error { return r.migrateUp(cmd.Context()) },
	})
	root.AddCommand(migrate, &cobra.Command{
		Use:   "health",
		Short: "Check PostgreSQL, PostGIS, Redis and the data directory; exit 4 when any check fails",
		Args:  cobra.NoArgs,
		RunE:  func(cmd *cobra.Command, _ []string) error { return r.health(cmd.Context()) },
	}, r.dataCommands())
	return root
}

func (r *runner) migrateUp(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, r.settings.MigrateTimeout)
	defer cancel()
	pool, err := store.Open(ctx, r.settings.DatabaseURL, r.settings.DatabasePassword)
	if err != nil {
		return err
	}
	defer pool.Close()
	r.log.InfoContext(ctx, "applying migrations")
	res, err := store.Migrate(ctx, pool)
	for _, m := range res.Applied {
		r.log.InfoContext(ctx, "migration applied", "version", m.Version, "name", m.Name)
	}
	if err != nil {
		r.log.ErrorContext(ctx, "migration failed", "error", err.Error())
		return err
	}
	out := gen.MigrationResult{Applied: []gen.AppliedMigration{}, Version: int(res.Version)}
	for _, m := range res.Applied {
		out.Applied = append(out.Applied, gen.AppliedMigration{Version: int(m.Version), Name: m.Name})
	}
	r.log.InfoContext(ctx, "schema is current", "version", res.Version)
	return r.result(out)
}

func (r *runner) health(ctx context.Context) error {
	s := r.settings
	status := health.Report(ctx, ServiceName, r.env.Version, health.Options{Timeout: s.HealthTimeout, Scrubber: r.redactor},
		health.Postgres("postgres", s.DatabaseURL, s.DatabasePassword),
		health.PostGIS("postgis-extension", s.DatabaseURL, s.DatabasePassword),
		health.Redis("redis", s.RedisURL, s.RedisPassword),
		health.DirWritable("data-dir", s.DataDir),
	)
	if err := r.result(status); err != nil {
		return err
	}
	if !health.Healthy(status) {
		var failed []string
		for _, c := range status.Checks {
			if !c.Ok {
				failed = append(failed, c.Name)
			}
		}
		r.log.WarnContext(ctx, "unhealthy", "failed_checks", failed)
		// The status printed above is the one document and names the failing checks; the
		// error only sets the exit code (SERVICE_UNHEALTHY, 4) and goes to stderr.
		return errs.New(gen.ErrServiceUnhealthy, errs.WithDetail("checks", failed))
	}
	return nil
}

// result prints the command's one JSON document.
func (r *runner) result(v any) error {
	r.wrote = true
	enc := json.NewEncoder(r.env.Stdout)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return errs.Wrap(gen.ErrInternal, err)
	}
	return nil
}

// fail reports err and returns its exit code: the error body on stdout as the one document,
// or, when a result was already printed, a log line on stderr. Causes go to the log only,
// scrubbed of secrets.
func (r *runner) fail(err error) int {
	e := errs.From(err)
	attrs := []any{"code", string(e.Code)}
	if e.Cause != nil {
		attrs = append(attrs, "cause", r.redactor.Scrub(e.Cause.Error()))
	}
	r.log.ErrorContext(r.ctx, e.Message, attrs...)
	if !r.wrote {
		_ = r.result(errs.Body(e))
	}
	return errs.ExitCode(e)
}
