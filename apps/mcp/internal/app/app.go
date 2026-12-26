// Package app runs the mcp process: `mcp` serves MCP over Streamable HTTP, `mcp healthcheck`
// asks a running server's /healthz (the Compose health check; the image has no shell or
// curl).
package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"time"

	"github.com/Bankole2000/starpath/apps/mcp/internal/config"
	"github.com/Bankole2000/starpath/apps/mcp/internal/gateway"
	"github.com/Bankole2000/starpath/apps/mcp/internal/server"
	"github.com/Bankole2000/starpath/packages/contracts/gen"
	"github.com/Bankole2000/starpath/packages/core/errs"
	"github.com/Bankole2000/starpath/packages/core/log"
)

// Env is the process's environment, so tests can run it in-process.
type Env struct {
	Args    []string
	Stdout  io.Writer
	Stderr  io.Writer
	Getenv  func(string) string
	Version string
	// Ready, when set, receives the address the server listens on once it serves.
	Ready func(addr string)
}

// HealthcheckTimeout bounds `mcp healthcheck`; the Compose check allows 5s.
const HealthcheckTimeout = 3 * time.Second

// Run runs the command in env.Args and returns the exit code (errors.md, Exit codes).
func Run(ctx context.Context, env Env) int {
	switch {
	case len(env.Args) == 0:
		return serve(ctx, env)
	case env.Args[0] == "healthcheck" && len(env.Args) == 1:
		return healthcheck(ctx, env)
	default:
		_, _ = fmt.Fprintln(env.Stderr, "usage: mcp [healthcheck]")
		return errs.ExitCode(errs.New(gen.ErrUsageInvalid))
	}
}

func serve(ctx context.Context, env Env) int {
	s, err := config.Load(env.Getenv)
	logger := log.New(env.Stderr, log.Options{Service: "mcp", Version: env.Version, Level: s.LogLevel, CoordinateDecimals: -1})
	if err != nil {
		return fail(logger, "the mcp service's settings are not valid", err)
	}
	handler, err := server.New(server.Deps{
		Gateway: gateway.New(s.GatewayURL, env.Version, s.GatewayTimeout),
		Log:     logger,
		Version: env.Version,
	})
	if err != nil {
		return fail(logger, "the MCP contract can't be loaded", errs.Wrap(gen.ErrInternal, err))
	}
	srv := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: s.ReadHeaderTimeout,
		ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelWarn),
	}
	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", s.ListenAddr)
	if err != nil {
		return fail(logger, "the mcp service can't listen", errs.Wrap(gen.ErrInternal, err))
	}
	logger.Info("listening", slog.String("addr", ln.Addr().String()))
	if env.Ready != nil {
		env.Ready(ln.Addr().String())
	}
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ln) }()
	select {
	case err := <-done:
		return fail(logger, "the mcp service stopped", errs.Wrap(gen.ErrInternal, err))
	case <-ctx.Done():
	}
	logger.Info("shutting down")
	sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), s.ShutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(sctx); err != nil {
		return fail(logger, "in-flight requests didn't finish in time", errs.Wrap(gen.ErrTimeout, err))
	}
	if err := <-done; err != nil && !errors.Is(err, http.ErrServerClosed) {
		return fail(logger, "the mcp service stopped", errs.Wrap(gen.ErrInternal, err))
	}
	return 0
}

// fail logs err with its error body and returns its exit code.
func fail(logger *slog.Logger, msg string, err error) int {
	body, _ := json.Marshal(errs.Body(err))
	logger.Error(msg, slog.String("code", string(errs.From(err).Code)), slog.String("error", string(body)))
	return errs.ExitCode(err)
}

// healthcheck asks the local server's /healthz, on the port of STARPATH_LISTEN_ADDR.
func healthcheck(ctx context.Context, env Env) int {
	addr := env.Getenv("STARPATH_LISTEN_ADDR")
	if addr == "" {
		addr = config.DefaultListenAddr
	}
	ctx, cancel := context.WithTimeout(ctx, HealthcheckTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://127.0.0.1:"+config.Port(addr)+"/healthz", nil)
	if err != nil {
		_, _ = fmt.Fprintln(env.Stderr, "healthcheck:", err)
		return errs.ExitCode(errs.New(gen.ErrServiceUnhealthy))
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		_, _ = fmt.Fprintln(env.Stderr, "healthcheck: the mcp service doesn't answer")
		return errs.ExitCode(errs.New(gen.ErrServiceUnhealthy))
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		_, _ = fmt.Fprintln(env.Stderr, "healthcheck: /healthz answered", resp.StatusCode)
		return errs.ExitCode(errs.New(gen.ErrServiceUnhealthy))
	}
	_, _ = fmt.Fprintln(env.Stdout, `{"status":"ok"}`)
	return 0
}
