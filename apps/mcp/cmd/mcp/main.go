// Command mcp is Starpath's MCP server (docs/TECHNICAL.md, Components): Streamable HTTP
// behind the gateway's /mcp. `mcp` serves it; `mcp healthcheck` checks a running server.
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/Bankole2000/starpath/apps/mcp/internal/app"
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
