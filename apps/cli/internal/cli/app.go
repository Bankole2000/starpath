// Package cli is the starpath command: its command tree, global flags, output and exit codes
// (docs/DESIGN.md, Command tree and Output conventions; docs/ROADMAP.md, M1 wave contract).
package cli

import (
	"context"
	"errors"
	"io"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/Bankole2000/starpath/apps/cli/internal/compose"
	"github.com/Bankole2000/starpath/apps/cli/internal/doctor"
	"github.com/Bankole2000/starpath/apps/cli/internal/remote"
	"github.com/Bankole2000/starpath/packages/contracts/gen"
	"github.com/Bankole2000/starpath/packages/core/errs"
)

// Env is what the command runs against. main fills it from the process; tests replace it.
type Env struct {
	Args      []string
	Stdin     io.Reader
	Stdout    io.Writer
	Stderr    io.Writer
	Getenv    func(string) string
	StdinTTY  bool // standard input is a terminal (prompts are possible)
	StdoutTTY bool
	StderrTTY bool
	Build     BuildInfo
	// Runner runs external commands (docker); nil means the host. Tests use a fake.
	Runner doctor.Runner
	// Exec runs docker compose for up, status, logs and down; nil means the host.
	Exec compose.Exec
	// Credentials keeps profile credentials; nil means the OS credential store. Tests use
	// a fake.
	Credentials remote.CredentialStore
	// ReadSecret asks for a secret on the terminal without echo (profile add); nil means
	// secrets are read from stdin.
	ReadSecret func(prompt string) (string, error)
}

// Globals are the flags every command takes (docs/DESIGN.md, Output conventions).
type Globals struct {
	JSON           bool
	NonInteractive bool
	DryRun         bool
	Timeout        time.Duration
	Verbose        bool
	Quiet          bool
	Profile        string
	Config         string
}

// App is shared by every command of one run.
type App struct {
	Env     Env
	Globals Globals
	Out     *Output
}

// CanPrompt reports whether the command may ask a question: only on a terminal and without
// --non-interactive (docs/DESIGN.md, Prompts).
func (a *App) CanPrompt() bool {
	return a.Env.StdinTTY && a.Env.StdoutTTY && !a.Globals.NonInteractive && !a.Globals.JSON
}

// Run executes the command line in env and returns the process exit code. ctx is cancelled
// on Ctrl+C (INTERRUPTED, 130); --timeout ends it with TIMEOUT (6).
func Run(ctx context.Context, env Env) int { return run(ctx, env, nil) }

// run is Run with a hook that adds commands, for tests.
func run(ctx context.Context, env Env, extend func(root *cobra.Command, app *App)) int {
	if env.Getenv == nil {
		env.Getenv = func(string) string { return "" }
	}
	app := &App{Env: env}
	// Until the flags are parsed (and when parsing fails), --json is taken from the raw
	// arguments, so a usage error is still one JSON document.
	app.Out = &Output{stdout: env.Stdout, stderr: env.Stderr, json: rawJSONFlag(env.Args), color: colorEnabled(env.StderrTTY, env.Getenv)}

	root := newRoot(app)
	if extend != nil {
		extend(root, app)
	}
	root.SetArgs(env.Args)
	root.SetIn(env.Stdin)
	root.SetOut(env.Stdout)
	root.SetErr(env.Stderr)

	var cancel context.CancelFunc = func() {}
	defer func() { cancel() }()
	root.PersistentPreRunE = func(cmd *cobra.Command, _ []string) error {
		g := app.Globals
		app.Out = &Output{
			stdout:  env.Stdout,
			stderr:  env.Stderr,
			json:    g.JSON,
			quiet:   g.Quiet,
			verbose: g.Verbose,
			color:   colorEnabled(env.StderrTTY, env.Getenv),
		}
		if err := validateGlobals(g); err != nil {
			return err
		}
		if err := checkProfileFlag(cmd, g); err != nil {
			return err
		}
		if g.Timeout > 0 {
			var c context.Context
			c, cancel = context.WithTimeout(cmd.Context(), g.Timeout) //nolint:gosec // cancel runs in the deferred call above
			cmd.SetContext(c)
		}
		return nil
	}

	wrapRunE(root)
	_, err := root.ExecuteContextC(ctx)
	if err == nil {
		return 0
	}
	var e *errs.Error
	if !errors.As(err, &e) {
		// Commands return *errs.Error (wrapRunE converts anything else), so an error that
		// isn't one comes from cobra parsing the command line.
		err = usageError(err)
	}
	return app.Out.Error(err)
}

func newRoot(app *App) *cobra.Command {
	root := &cobra.Command{
		Use:   "starpath",
		Short: "Run and operate a Starpath geospatial deployment",
		Long: "starpath sets up, runs and inspects a self-hosted Starpath deployment.\n\n" +
			"Results go to stdout (one JSON document with --json) and diagnostics to stderr.\n" +
			"Exit codes are listed by `starpath docs`.",
		SilenceErrors: true,
		SilenceUsage:  true,
		CompletionOptions: cobra.CompletionOptions{
			DisableDefaultCmd: true, // replaced by our completion command
		},
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	f := root.PersistentFlags()
	f.BoolVar(&app.Globals.JSON, "json", false, "print the result as one JSON document on stdout")
	f.BoolVar(&app.Globals.NonInteractive, "non-interactive", false, "never prompt; fail instead when input is needed")
	f.BoolVar(&app.Globals.DryRun, "dry-run", false, "show what would change without changing anything (where meaningful)")
	f.DurationVar(&app.Globals.Timeout, "timeout", 0, "stop after this long, e.g. 30s or 5m (0: the command's own limit)")
	f.BoolVarP(&app.Globals.Verbose, "verbose", "v", false, "print more detail on stderr")
	f.BoolVarP(&app.Globals.Quiet, "quiet", "q", false, "print only results, warnings and errors")
	f.StringVar(&app.Globals.Profile, "profile", "", "remote deployment profile, for commands that use a gateway")
	f.StringVar(&app.Globals.Config, "config", "", "path to starpath.yaml (default: ./starpath.yaml)")
	root.SetFlagErrorFunc(func(_ *cobra.Command, err error) error { return usageError(err) })

	root.AddCommand(
		newInitCmd(app),
		newConfigCmd(app),
		newDoctorCmd(app),
		newUpCmd(app),
		newStatusCmd(app),
		newLogsCmd(app),
		newDownCmd(app),
		newDataCmd(app),
		newProfileCmd(app),
		newAppsCmd(app),
		newAgentsCmd(app),
		newApprovalsCmd(app),
		newMCPCmd(app),
		newVersionCmd(app),
		newCompletionCmd(app),
		newDocsCmd(app),
	)
	return root
}

func validateGlobals(g Globals) error {
	switch {
	case g.Verbose && g.Quiet:
		return errs.New(gen.ErrUsageInvalid, errs.WithMessage("--verbose and --quiet can't be used together."))
	case g.Timeout < 0:
		return errs.New(gen.ErrUsageInvalid, errs.WithMessage("--timeout must not be negative."))
	}
	return nil
}

// UsesGateway is the annotation of commands that talk to a gateway and so take --profile
// (remote.Resolve). Local commands (init, up, status, data, …) manage the deployment folder
// they run in, and profile commands name their profile as an argument.
const UsesGateway = "starpath/uses-gateway"

func checkProfileFlag(cmd *cobra.Command, g Globals) error {
	if g.Profile == "" || cmd.Annotations[UsesGateway] == "true" {
		return nil
	}
	return errs.New(gen.ErrUsageInvalid,
		errs.WithMessage("%q doesn't take --profile.", cmd.CommandPath()),
		errs.WithHint("--profile chooses the gateway of commands that use one; leave it out here."))
}

// noArgs rejects arguments to a command that has subcommands or takes none, as a usage error
// that names the unknown command.
func noArgs(cmd *cobra.Command, args []string) error {
	if len(args) == 0 {
		return nil
	}
	if !cmd.HasSubCommands() {
		return errs.New(gen.ErrUsageInvalid,
			errs.WithMessage("%q takes no arguments, but got %q.", cmd.CommandPath(), args[0]),
			errs.WithHint("Run `"+cmd.CommandPath()+" --help` for its usage."),
			errs.WithDetail("argument", args[0]))
	}
	return errs.New(gen.ErrUsageInvalid,
		errs.WithMessage("Unknown command %q for %q.", args[0], cmd.CommandPath()),
		errs.WithHint("Run `"+cmd.CommandPath()+" --help` to see the commands."),
		errs.WithDetail("command", args[0]))
}

func usageError(err error) error {
	msg := err.Error()
	if msg != "" {
		msg = strings.ToUpper(msg[:1]) + msg[1:]
	}
	if !strings.HasSuffix(msg, ".") {
		msg += "."
	}
	return errs.Wrap(gen.ErrUsageInvalid, err,
		errs.WithMessage("%s", msg),
		errs.WithHint("Run `starpath --help` to see the commands and flags."))
}

// wrapRunE makes every command return an *errs.Error: anything else becomes INTERNAL, and
// context errors TIMEOUT or INTERRUPTED (errs.From).
func wrapRunE(cmd *cobra.Command) {
	if run := cmd.RunE; run != nil {
		cmd.RunE = func(c *cobra.Command, args []string) error {
			if err := run(c, args); err != nil {
				return errs.From(err)
			}
			return nil
		}
	}
	for _, sub := range cmd.Commands() {
		wrapRunE(sub)
	}
}

// rawJSONFlag reports whether --json is on the command line, before flag parsing.
func rawJSONFlag(args []string) bool {
	for _, a := range args {
		if a == "--" {
			return false
		}
		if a == "--json" || a == "--json=true" || a == "--json=1" {
			return true
		}
	}
	return false
}
