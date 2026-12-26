package cli

import (
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/Bankole2000/starpath/apps/cli/internal/deploy"
	"github.com/Bankole2000/starpath/apps/cli/internal/doctor"
	"github.com/Bankole2000/starpath/packages/contracts/gen"
	"github.com/Bankole2000/starpath/packages/core/config"
	"github.com/Bankole2000/starpath/packages/core/errs"
)

// configPath is --config, or starpath.yaml in the current folder.
func (a *App) configPath() string {
	if a.Globals.Config != "" {
		return a.Globals.Config
	}
	return config.FileName
}

func newInitCmd(app *App) *cobra.Command {
	var name, dir string
	var force bool
	cmd := &cobra.Command{
		Use:   "init",
		Short: "Create a deployment: starpath.yaml, the Compose bundle and generated secrets",
		Long: "Create a deployment folder: starpath.yaml, compose.yaml and the images it builds, a .env\n" +
			"for Compose, generated passwords and the bootstrap operator credential in secrets/ (mode 0600),\n" +
			"and the data folder.\n" +
			"It refuses to overwrite a deployment without --force; existing secrets are always kept.",
		Args: noArgs,
		RunE: func(*cobra.Command, []string) error {
			res, err := deploy.Init(deploy.InitOptions{
				Dir: dir, Name: name, Version: app.Env.Build.Version, Force: force, DryRun: app.Globals.DryRun,
			})
			if err != nil {
				return err
			}
			return app.Out.Result(res, func(w io.Writer) error {
				verb := "Created"
				if res.DryRun {
					verb = "Would create"
				}
				var b strings.Builder
				fmt.Fprintf(&b, "%s deployment %q in %s\n", verb, res.Deployment, res.Directory)
				for _, f := range res.Files {
					fmt.Fprintf(&b, "  %-11s  %s\n", f.Action, f.Path)
				}
				fmt.Fprintf(&b, "Data folder: %s\n", res.DataDir)
				if !res.DryRun {
					b.WriteString("Next: edit starpath.yaml, then run `starpath doctor`.\n")
				}
				_, err := io.WriteString(w, b.String())
				return err
			})
		},
	}
	cmd.Flags().StringVar(&name, "name", deploy.DefaultName, "deployment name (lower case letters, digits and hyphens)")
	cmd.Flags().StringVar(&dir, "dir", ".", "deployment folder (created if missing)")
	cmd.Flags().BoolVar(&force, "force", false, "rewrite an existing deployment's files (secrets are kept)")
	return cmd
}

func newConfigCmd(app *App) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "config",
		Short: "Work with starpath.yaml",
		Args:  noArgs,
	}
	cmd.AddCommand(&cobra.Command{
		Use:   "validate",
		Short: "Check starpath.yaml against its schema; list every problem with its path (exit 2)",
		Args:  noArgs,
		RunE: func(*cobra.Command, []string) error {
			loaded, err := config.Load(app.configPath(), app.Env.Getenv)
			if err != nil {
				if problems := config.Problems(err); len(problems) > 0 && !app.Out.JSON() {
					// Text mode prints only the message and hint, so list the problems first.
					for _, p := range problems {
						path := p.Path
						if path == "" {
							path = "(file)"
						}
						app.Out.Warnf("%s: %s (%s)", path, p.Message, p.Source)
					}
				}
				return err
			}
			res := gen.ConfigValidation{Valid: true, Path: loaded.Path, Deployment: loaded.Config.Deployment.Name}
			return app.Out.Result(res, func(w io.Writer) error {
				_, err := fmt.Fprintf(w, "%s is valid (deployment %q).\n", res.Path, res.Deployment)
				return err
			})
		},
	})
	return cmd
}

func newDoctorCmd(app *App) *cobra.Command {
	return &cobra.Command{
		Use:   "doctor",
		Short: "Check Docker, Compose, ports, disk, memory and the configuration; each problem with a fix",
		Long: "Check the host and the deployment's configuration before `starpath up`.\n" +
			"Exit codes: 0 when nothing failed, 3 when Docker or Docker Compose is the problem, 1 otherwise.\n" +
			"Minimums: " + doctor.MinDiskGBVar + fmt.Sprintf(" (default %g GB free for the data folder), ", doctor.DefaultMinDiskGB) +
			doctor.MinMemoryGBVar + fmt.Sprintf(" (default %g GB for Docker).", doctor.DefaultMinMemoryGB),
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			res := doctor.Run(cmd.Context(), doctor.Options{
				Runner:     app.Env.Runner,
				ConfigPath: app.configPath(),
				Getenv:     app.Env.Getenv,
			})
			if err := app.Out.Result(res.Report, func(w io.Writer) error { return writeDoctor(app.Out, w, res.Report) }); err != nil {
				return err
			}
			if res.Err != nil {
				return errs.From(res.Err)
			}
			return nil
		},
	}
}

func writeDoctor(o *Output, w io.Writer, r gen.DoctorReport) error {
	var b strings.Builder
	for _, c := range r.Checks {
		state := StateOK
		switch c.Status {
		case gen.DoctorReportChecksElemStatusWarning, gen.DoctorReportChecksElemStatusSkipped:
			state = StateWarning
		case gen.DoctorReportChecksElemStatusFailed:
			state = StateFailed
		}
		line := fmt.Sprintf("%-8s %-10s", strings.ToUpper(string(c.Status)), c.Name)
		if c.Detail != nil {
			line += "  " + *c.Detail
		}
		b.WriteString(o.Paint(state, line) + "\n")
		if c.Fix != nil {
			fmt.Fprintf(&b, "         fix: %s\n", *c.Fix)
		}
	}
	if r.Ok {
		b.WriteString("Everything needed to run `starpath up` is in place.\n")
	}
	_, err := io.WriteString(w, b.String())
	return err
}
