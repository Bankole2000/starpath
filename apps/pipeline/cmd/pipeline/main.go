// Command pipeline is Starpath's dataset pipeline worker. The CLI runs it inside the
// Compose network: docker compose run --rm pipeline <command> --json.
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/Bankole2000/starpath/apps/pipeline/internal/app"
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
