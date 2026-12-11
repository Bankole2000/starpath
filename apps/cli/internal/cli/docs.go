package cli

import (
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/Bankole2000/starpath/packages/contracts/gen"
)

// Docs is the machine-readable command documentation of `starpath docs --json`: every
// command with its flags, the global flags, the exit codes and the error codes. Agents read
// it instead of parsing --help. Fields are only ever added (DocsVersion stays 1 until a
// field changes meaning).
type Docs struct {
	DocsVersion int          `json:"docsVersion"`
	Name        string       `json:"name"`
	Version     string       `json:"version"`
	GlobalFlags []DocFlag    `json:"globalFlags"`
	Commands    []DocCommand `json:"commands"`
	ExitCodes   []DocExit    `json:"exitCodes"`
	Errors      []DocError   `json:"errors"`
}

type DocCommand struct {
	Path        string    `json:"path"`
	Usage       string    `json:"usage"`
	Short       string    `json:"short"`
	Long        string    `json:"long,omitempty"`
	Args        []string  `json:"validArgs,omitempty"`
	Flags       []DocFlag `json:"flags"`
	Runs        bool      `json:"runnable"`
	Subcommands []string  `json:"subcommands,omitempty"`
}

type DocFlag struct {
	Name      string `json:"name"`
	Shorthand string `json:"shorthand,omitempty"`
	Type      string `json:"type"`
	Default   string `json:"default"`
	Usage     string `json:"usage"`
}

type DocExit struct {
	Code    int    `json:"code"`
	Meaning string `json:"meaning"`
}

type DocError struct {
	Code     string `json:"code"`
	ExitCode int    `json:"exitCode"`
	Message  string `json:"message"`
	Hint     string `json:"hint"`
}

func newDocsCmd(app *App) *cobra.Command {
	return &cobra.Command{
		Use:   "docs",
		Short: "Print the documentation of every command (use --json for tools and agents)",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			d := BuildDocs(cmd.Root(), app.Env.Build.Version)
			return app.Out.Result(d, func(w io.Writer) error { return writeDocsText(w, d) })
		},
	}
}

// BuildDocs documents root and its visible subcommands, sorted by path.
func BuildDocs(root *cobra.Command, version string) Docs {
	root.InitDefaultHelpCmd()
	d := Docs{DocsVersion: 1, Name: root.Name(), Version: version, GlobalFlags: flags(root.PersistentFlags())}
	var walk func(c *cobra.Command)
	walk = func(c *cobra.Command) {
		if c.Hidden {
			return
		}
		dc := DocCommand{
			Path:  c.CommandPath(),
			Usage: c.UseLine(),
			Short: c.Short,
			Long:  c.Long,
			Args:  c.ValidArgs,
			Flags: flags(c.LocalNonPersistentFlags()),
			Runs:  c.Runnable(),
		}
		for _, sub := range c.Commands() {
			if !sub.Hidden {
				dc.Subcommands = append(dc.Subcommands, sub.Name())
			}
		}
		d.Commands = append(d.Commands, dc)
		for _, sub := range c.Commands() {
			walk(sub)
		}
	}
	walk(root)
	slices.SortFunc(d.Commands, func(a, b DocCommand) int { return strings.Compare(a.Path, b.Path) })

	for code, meaning := range gen.ExitCodes {
		d.ExitCodes = append(d.ExitCodes, DocExit{Code: code, Meaning: meaning})
	}
	slices.SortFunc(d.ExitCodes, func(a, b DocExit) int { return a.Code - b.Code })
	for code, info := range gen.Errors {
		d.Errors = append(d.Errors, DocError{Code: string(code), ExitCode: info.ExitCode, Message: info.Message, Hint: info.Hint})
	}
	slices.SortFunc(d.Errors, func(a, b DocError) int { return strings.Compare(a.Code, b.Code) })
	return d
}

func flags(fs *pflag.FlagSet) []DocFlag {
	out := []DocFlag{}
	fs.VisitAll(func(f *pflag.Flag) {
		if f.Hidden || f.Name == "help" {
			return
		}
		out = append(out, DocFlag{Name: f.Name, Shorthand: f.Shorthand, Type: f.Value.Type(), Default: f.DefValue, Usage: f.Usage})
	})
	return out
}

func writeDocsText(w io.Writer, d Docs) error {
	var b strings.Builder
	fmt.Fprintf(&b, "%s %s\n\nCommands\n", d.Name, d.Version)
	for _, c := range d.Commands {
		if c.Runs {
			fmt.Fprintf(&b, "  %-28s  %s\n", c.Path, c.Short)
		}
	}
	b.WriteString("\nGlobal flags\n")
	for _, f := range d.GlobalFlags {
		fmt.Fprintf(&b, "  --%-26s  %s\n", f.Name, f.Usage)
	}
	b.WriteString("\nExit codes\n")
	for _, e := range d.ExitCodes {
		fmt.Fprintf(&b, "  %-28d  %s\n", e.Code, e.Meaning)
	}
	b.WriteString("\nError codes: starpath docs --json lists them with their exit codes and hints.\n")
	_, err := io.WriteString(w, b.String())
	return err
}
