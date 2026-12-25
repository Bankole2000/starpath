// Package app runs the gateway process: `gateway` serves the API, `gateway healthcheck`
// asks a running gateway's /healthz (the Compose health check; the image has no shell or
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

	"github.com/redis/go-redis/v9"

	"github.com/Bankole2000/starpath/apps/gateway/internal/config"
	"github.com/Bankole2000/starpath/apps/gateway/internal/httpapi"
	"github.com/Bankole2000/starpath/packages/contracts/gen"
	"github.com/Bankole2000/starpath/packages/core/approvals"
	"github.com/Bankole2000/starpath/packages/core/authz"
	"github.com/Bankole2000/starpath/packages/core/errs"
	"github.com/Bankole2000/starpath/packages/core/log"
	"github.com/Bankole2000/starpath/packages/core/store"
)

// Env is the process's environment, so tests can run it in-process.
type Env struct {
	Args    []string
	Stdout  io.Writer
	Stderr  io.Writer
	Getenv  func(string) string
	Version string
	// Ready, when set, receives the address the gateway listens on once it serves.
	Ready func(addr string)
}

// HealthcheckTimeout bounds `gateway healthcheck`; the Compose check allows 5s.
const HealthcheckTimeout = 3 * time.Second

// Run runs the command in env.Args and returns the exit code (errors.md, Exit codes).
func Run(ctx context.Context, env Env) int {
	switch {
	case len(env.Args) == 0:
		return serve(ctx, env)
	case env.Args[0] == "healthcheck" && len(env.Args) == 1:
		return healthcheck(ctx, env)
	default:
		_, _ = fmt.Fprintln(env.Stderr, "usage: gateway [healthcheck]")
		return errs.ExitCode(errs.New(gen.ErrUsageInvalid))
	}
}

func serve(ctx context.Context, env Env) int {
	redactor := &log.Redactor{}
	s, err := config.Load(env.Getenv)
	redactor.Add(s.Secrets()...)
	logger := log.New(env.Stderr, log.Options{Service: "gateway", Version: env.Version, Level: s.LogLevel,
		CoordinateDecimals: -1, Redactor: redactor})
	if err != nil {
		return fail(logger, "the gateway's settings are not valid", err)
	}

	pool, err := store.Open(ctx, s.DatabaseURL, s.DatabasePassword)
	if err != nil {
		return fail(logger, "the database can't be reached", err)
	}
	defer pool.Close()
	opts, err := redis.ParseURL(s.RedisURL)
	if err != nil {
		return fail(logger, "the Redis URL is not valid", errs.New(gen.ErrConfigInvalid,
			errs.WithMessage("STARPATH_REDIS_URL is not a Redis URL.")))
	}
	if s.RedisPassword != "" {
		opts.Password = s.RedisPassword
	}
	rdb := redis.NewClient(opts)
	defer func() { _ = rdb.Close() }()

	// The bootstrap operator: secrets/operator_token becomes the one operator credential.
	if err := authz.EnsureOperator(ctx, pool, s.OperatorToken); err != nil {
		return fail(logger, "the bootstrap operator credential can't be set up", err)
	}

	handler := httpapi.New(httpapi.Deps{
		Auth:         authz.NewAuthenticator(pool, s.Authz),
		Limiter:      &authz.Limiter{Redis: rdb},
		Log:          logger,
		Metrics:      httpapi.NewMetrics(),
		CORSOrigins:  s.CORSOrigins,
		Pool:         pool,
		Settings:     s.Authz,
		Approvals:    approvals.New(pool, s.Approvals, s.Authz.SearchMaxResults),
		MaxBodyBytes: s.MaxBodyBytes,
	})
	srv := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: s.ReadHeaderTimeout,
		ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelWarn),
	}
	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", s.ListenAddr)
	if err != nil {
		return fail(logger, "the gateway can't listen", errs.Wrap(gen.ErrInternal, err))
	}
	logger.Info("listening", slog.String("addr", ln.Addr().String()))
	if env.Ready != nil {
		env.Ready(ln.Addr().String())
	}

	done := make(chan error, 1)
	go func() { done <- srv.Serve(ln) }()
	select {
	case err := <-done:
		return fail(logger, "the gateway stopped", errs.Wrap(gen.ErrInternal, err))
	case <-ctx.Done():
	}
	logger.Info("shutting down")
	sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), s.ShutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(sctx); err != nil {
		return fail(logger, "in-flight requests didn't finish in time", errs.Wrap(gen.ErrTimeout, err))
	}
	if err := <-done; err != nil && !errors.Is(err, http.ErrServerClosed) {
		return fail(logger, "the gateway stopped", errs.Wrap(gen.ErrInternal, err))
	}
	return 0
}

// fail logs err with its error body (never the secrets the redactor holds) and returns
// its exit code.
func fail(logger *slog.Logger, msg string, err error) int {
	body, _ := json.Marshal(errs.Body(err))
	logger.Error(msg, slog.String("code", string(errs.From(err).Code)), slog.String("error", string(body)))
	return errs.ExitCode(err)
}

// healthcheck asks the local gateway's /healthz, on the port of STARPATH_LISTEN_ADDR.
func healthcheck(ctx context.Context, env Env) int {
	addr := env.Getenv("STARPATH_LISTEN_ADDR")
	if addr == "" {
		addr = config.DefaultListenAddr
	}
	ctx, cancel := context.WithTimeout(ctx, HealthcheckTimeout)
	defer cancel()
	url := "http://127.0.0.1:" + config.Port(addr) + "/healthz"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		_, _ = fmt.Fprintln(env.Stderr, "healthcheck:", err)
		return errs.ExitCode(errs.New(gen.ErrServiceUnhealthy))
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		_, _ = fmt.Fprintln(env.Stderr, "healthcheck: the gateway doesn't answer")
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
