package health

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// Postgres checks that PostgreSQL accepts a connection to databaseURL (with password, which
// may be "" for trust authentication) and answers a query. The detail is the server version.
func Postgres(name, databaseURL, password string) Check {
	return Check{Name: name, Run: func(ctx context.Context) (string, error) {
		conn, err := connect(ctx, databaseURL, password)
		if err != nil {
			return "", err
		}
		defer func() { _ = conn.Close(context.WithoutCancel(ctx)) }()
		var version string
		if err := conn.QueryRow(ctx, "SHOW server_version").Scan(&version); err != nil {
			return "", fmt.Errorf("query failed: %w", safeErr(err))
		}
		return "PostgreSQL " + version, nil
	}}
}

// PostGIS checks that the PostGIS extension is installed in the database. The detail is
// its version.
func PostGIS(name, databaseURL, password string) Check {
	return Check{Name: name, Run: func(ctx context.Context) (string, error) {
		conn, err := connect(ctx, databaseURL, password)
		if err != nil {
			return "", err
		}
		defer func() { _ = conn.Close(context.WithoutCancel(ctx)) }()
		var version *string
		err = conn.QueryRow(ctx, "SELECT extversion FROM pg_extension WHERE extname = 'postgis'").Scan(&version)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && version == nil) {
			return "", errors.New("the postgis extension is not installed (run migrations)")
		}
		if err != nil {
			return "", fmt.Errorf("query failed: %w", safeErr(err))
		}
		return "PostGIS " + *version, nil
	}}
}

func connect(ctx context.Context, databaseURL, password string) (*pgx.Conn, error) {
	cfg, err := pgx.ParseConfig(databaseURL)
	if err != nil {
		return nil, errors.New("the database URL is not valid")
	}
	if password != "" {
		cfg.Password = password
	}
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("cannot connect to %s:%d: %w", cfg.Host, cfg.Port, safeErr(err))
	}
	return conn, nil
}

// safeErr keeps the cause's meaning but drops connection strings and passwords that some
// drivers include in error text.
func safeErr(err error) error {
	var ne net.Error
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return context.DeadlineExceeded
	case errors.As(err, &ne) && ne.Timeout():
		return context.DeadlineExceeded
	}
	msg := err.Error()
	if i := strings.LastIndex(msg, ": "); i >= 0 {
		msg = msg[i+2:]
	}
	return errors.New(msg)
}

// Redis checks that Redis at redisURL (redis://host:port/db) answers PING, authenticating
// with password when it is not "". It speaks the few protocol lines it needs, so core does
// not depend on a Redis client library.
func Redis(name, redisURL, password string) Check {
	return Check{Name: name, Run: func(ctx context.Context) (string, error) {
		u, err := url.Parse(redisURL)
		if err != nil || u.Scheme != "redis" || u.Host == "" {
			return "", errors.New("the Redis URL is not valid")
		}
		host := u.Host
		if u.Port() == "" {
			host = net.JoinHostPort(u.Hostname(), "6379")
		}
		var d net.Dialer
		conn, err := d.DialContext(ctx, "tcp", host)
		if err != nil {
			return "", fmt.Errorf("cannot connect to %s: %w", host, safeErr(err))
		}
		defer func() { _ = conn.Close() }()
		if deadline, ok := ctx.Deadline(); ok {
			_ = conn.SetDeadline(deadline)
		} else {
			_ = conn.SetDeadline(time.Now().Add(DefaultTimeout))
		}
		r := bufio.NewReader(conn)
		if password != "" {
			if err := command(conn, r, "+OK", "AUTH", password); err != nil {
				return "", fmt.Errorf("authentication failed: %w", err)
			}
		}
		if err := command(conn, r, "+PONG", "PING"); err != nil {
			return "", err
		}
		return "", nil
	}}
}

// command sends one RESP command and checks the one-line reply.
func command(conn net.Conn, r *bufio.Reader, want string, args ...string) error {
	var b strings.Builder
	fmt.Fprintf(&b, "*%d\r\n", len(args))
	for _, a := range args {
		fmt.Fprintf(&b, "$%d\r\n%s\r\n", len(a), a)
	}
	if _, err := conn.Write([]byte(b.String())); err != nil {
		return safeErr(err)
	}
	line, err := r.ReadString('\n')
	if err != nil {
		return safeErr(err)
	}
	line = strings.TrimRight(line, "\r\n")
	if line != want {
		if strings.HasPrefix(line, "-") {
			// Redis error replies are short codes and messages, e.g. "-NOAUTH ..." or
			// "-WRONGPASS ...", never the password.
			return errors.New(strings.TrimPrefix(line, "-"))
		}
		return fmt.Errorf("unexpected reply %q", line)
	}
	return nil
}
