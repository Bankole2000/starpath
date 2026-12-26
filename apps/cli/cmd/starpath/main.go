// Command starpath sets up, runs and inspects a Starpath deployment (docs/DESIGN.md).
package main

import (
	"context"
	"os"
	"os/signal"

	"golang.org/x/term"

	"github.com/Bankole2000/starpath/apps/cli/internal/cli"
)

// Set by release builds with -ldflags "-X main.version=… -X main.commit=… -X main.date=…".
var (
	version string
	commit  string
	date    string
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	code := cli.Run(ctx, cli.Env{
		Args:      os.Args[1:],
		Stdin:     os.Stdin,
		Stdout:    os.Stdout,
		Stderr:    os.Stderr,
		Getenv:    os.Getenv,
		StdinTTY:  term.IsTerminal(int(os.Stdin.Fd())),  //nolint:gosec // file descriptors fit in an int
		StdoutTTY: term.IsTerminal(int(os.Stdout.Fd())), //nolint:gosec // file descriptors fit in an int
		StderrTTY: term.IsTerminal(int(os.Stderr.Fd())), //nolint:gosec // file descriptors fit in an int
		Build:     cli.NewBuildInfo(version, commit, date),
		ReadSecret: func(prompt string) (string, error) {
			_, _ = os.Stderr.WriteString(prompt)
			b, err := term.ReadPassword(int(os.Stdin.Fd())) //nolint:gosec // file descriptors fit in an int
			_, _ = os.Stderr.WriteString("\n")
			return string(b), err
		},
	})
	stop()
	os.Exit(code)
}
