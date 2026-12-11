package log_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/Bankole2000/starpath/packages/core/log"
)

const (
	dbPassword    = "s3cr3t-db-password-81f2"
	redisPassword = "redis-pass-0c9d77"
)

func newLogger(t *testing.T, level string) (*slog.Logger, *bytes.Buffer) {
	t.Helper()
	var buf bytes.Buffer
	r := &log.Redactor{}
	r.Add(dbPassword, redisPassword)
	return log.New(&buf, log.Options{Service: "pipeline", Version: "0.1.0", Level: level, CoordinateDecimals: -1, Redactor: r}), &buf
}

func lines(t *testing.T, buf *bytes.Buffer) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, l := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
		var m map[string]any
		if err := json.Unmarshal([]byte(l), &m); err != nil {
			t.Fatalf("not a JSON line: %q", l)
		}
		out = append(out, m)
	}
	return out
}

func TestSecretsNeverReachTheOutput(t *testing.T) {
	logger, buf := newLogger(t, "debug")
	ctx := context.Background()
	logger.InfoContext(ctx, "connecting with password "+dbPassword)
	logger.Info("dsn", "url", "postgres://starpath:"+dbPassword+"@postgres:5432/starpath")
	logger.Error("failed", "err", errors.New("auth "+redisPassword+" rejected"))
	logger.Info("headers", "Authorization", "Bearer abc.def", "api_key", "k-123", "db_password", "anything")
	logger.Info("grouped", slog.Group("redis", slog.String("password", "x"), slog.String("note", "uses "+redisPassword)))
	logger.With("conn", "pw="+dbPassword).Info("with attrs")

	out := buf.String()
	for _, s := range []string{dbPassword, redisPassword, "abc.def", "k-123"} {
		if strings.Contains(out, s) {
			t.Errorf("secret %q leaked into log output:\n%s", s, out)
		}
	}
	if !strings.Contains(out, log.Redacted) {
		t.Error("expected redaction markers")
	}
}

func TestCoordinatesAreRounded(t *testing.T) {
	logger, buf := newLogger(t, "info")
	logger.Info("position", "lat", 6.524379123, "lon", 3.379205811, "accuracy", 4.123456)
	m := lines(t, buf)[0]
	if m["lat"] != 6.524 || m["lon"] != 3.379 {
		t.Fatalf("coordinates not rounded to 3 decimals: lat=%v lon=%v", m["lat"], m["lon"])
	}
	if m["accuracy"] != 4.123456 {
		t.Errorf("non-coordinate value changed: %v", m["accuracy"])
	}
}

func TestStandardFieldsAndRequestID(t *testing.T) {
	logger, buf := newLogger(t, "info")
	logger.InfoContext(log.WithRequestID(context.Background(), "req-42"), "imported")
	logger.Debug("hidden at info level")
	got := lines(t, buf)
	if len(got) != 1 {
		t.Fatalf("want 1 line (debug filtered), got %d", len(got))
	}
	m := got[0]
	for k, want := range map[string]any{"service": "pipeline", "version": "0.1.0", "request_id": "req-42", "msg": "imported", "level": "INFO"} {
		if m[k] != want {
			t.Errorf("%s = %v, want %v", k, m[k], want)
		}
	}
	if _, ok := m["time"]; !ok {
		t.Error("no time field")
	}
}

func TestParseLevelAndSecretKeys(t *testing.T) {
	if log.ParseLevel("warn") != slog.LevelWarn || log.ParseLevel("nonsense") != slog.LevelInfo {
		t.Error("ParseLevel")
	}
	for _, k := range []string{"password", "PGPASSWORD", "client-secret", "access_token", "Cookie"} {
		if !log.IsSecretKey(k) {
			t.Errorf("%s should be a secret key", k)
		}
	}
	if log.IsSecretKey("region") {
		t.Error("region is not a secret key")
	}
}
