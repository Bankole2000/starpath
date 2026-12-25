// Command gateway is Starpath's single HTTP entry point (docs/TECHNICAL.md, Components).
// `gateway` serves the API; `gateway healthcheck` checks a running gateway.
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/Bankole2000/starpath/apps/gateway/internal/app"
)

// Set by release builds with -ldflags "-X main.version=…".
var version string

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := app.Run(ctx, app.Env{
		Args:    os.Args[1:],
		Stdout:  os.Stdout,
		Stderr:  os.Stderr,
		Getenv:  os.Getenv,
		Version: version,
	})
	stop()
	os.Exit(code)
}
