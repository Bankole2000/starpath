package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Bankole2000/starpath/packages/contracts/gen"
	"github.com/Bankole2000/starpath/packages/core/errs"
)

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func secretFile(t *testing.T, value string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(p, []byte(value+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

const token = "sp_op_abcdefgh_0123456789abcdefghijklmnopqrstuvwxyzABCDEFG"

func minimal(t *testing.T) map[string]string {
	return map[string]string{
		"STARPATH_DATABASE_URL":        "postgres://starpath@postgres:5432/starpath",
		"STARPATH_REDIS_URL":           "redis://redis:6379/0",
		"STARPATH_OPERATOR_TOKEN_FILE": secretFile(t, token),
	}
}

func TestLoadDefaults(t *testing.T) {
	s, err := Load(env(minimal(t)))
	if err != nil {
		t.Fatal(err)
	}
	if s.ListenAddr != ":19480" || len(s.CORSOrigins) != 1 || s.CORSOrigins[0] != "http://127.0.0.1:19483" ||
		s.ReadHeaderTimeout != 10*time.Second || s.ShutdownTimeout != 10*time.Second || s.LogLevel != "info" {
		t.Errorf("defaults: %+v", s)
	}
	if s.OperatorToken != token {
		t.Error("the operator token wasn't read (or kept its line ending)")
	}
	if s.Authz.DefaultLimit.RPS != 50 || s.Authz.CredentialTTL != 90*24*time.Hour {
		t.Errorf("authz defaults: %+v", s.Authz)
	}
	if s.MaxBodyBytes != 1<<20 || s.Approvals.TTL != 24*time.Hour || len(s.Approvals.RequiredActions) != 1 {
		t.Errorf("body limit %d, approvals %+v", s.MaxBodyBytes, s.Approvals)
	}
	if s.DeploymentName != "starpath" || s.MinCLIVersion != "0.2.0" || s.ApprovalExpiryInterval != time.Minute || s.MCPURL != "" {
		t.Errorf("deployment %q, CLI %q, expiry %v, MCP %q", s.DeploymentName, s.MinCLIVersion, s.ApprovalExpiryInterval, s.MCPURL)
	}
}

func TestLoadOverridesAndSecretFiles(t *testing.T) {
	m := minimal(t)
	m["STARPATH_LISTEN_ADDR"] = "127.0.0.1:8080"
	m["GATEWAY_CORS_ORIGINS"] = "http://127.0.0.1:19483, https://console.example.com/"
	m["STARPATH_DATABASE_PASSWORD_FILE"] = secretFile(t, "db-pass")
	m["STARPATH_REDIS_PASSWORD_FILE"] = secretFile(t, "redis-pass")
	m["RATE_LIMIT_DEFAULT_RPS"] = "5"
	m["GATEWAY_SHUTDOWN_TIMEOUT"] = "30s"
	s, err := Load(env(m))
	if err != nil {
		t.Fatal(err)
	}
	if s.ListenAddr != "127.0.0.1:8080" || len(s.CORSOrigins) != 2 || s.CORSOrigins[1] != "https://console.example.com" ||
		s.DatabasePassword != "db-pass" || s.RedisPassword != "redis-pass" || s.Authz.DefaultLimit.RPS != 5 ||
		s.ShutdownTimeout != 30*time.Second {
		t.Errorf("overrides: %+v", s)
	}
	if got := s.Secrets(); len(got) != 3 || got[0] != "db-pass" || got[2] != token {
		t.Errorf("secrets: %d values", len(got))
	}
}

func TestLoadListsEveryProblemWithoutSecrets(t *testing.T) {
	_, err := Load(env(map[string]string{
		"STARPATH_LISTEN_ADDR":             "nowhere",
		"GATEWAY_CORS_ORIGINS":             "javascript:alert(1)",
		"GATEWAY_READ_HEADER_TIMEOUT":      "soon",
		"RATE_LIMIT_DEFAULT_BURST":         "0",
		"GATEWAY_MAX_BODY_BYTES":           "12",
		"APPROVAL_TTL_HOURS":               "never",
		"STARPATH_MCP_URL":                 "mcp:19481",
		"CLI_MIN_VERSION":                  "v0.2",
		"GATEWAY_APPROVAL_EXPIRY_INTERVAL": "-1s",
		"STARPATH_REDIS_PASSWORD_FILE":     filepath.Join(t.TempDir(), "missing"),
		"STARPATH_DATABASE_PASSWORD_FILE":  "",
	}))
	if !errs.Is(err, gen.ErrConfigInvalid) {
		t.Fatalf("got %v, want CONFIG_INVALID", err)
	}
	var e *errs.Error
	if !errors.As(err, &e) {
		t.Fatal(err)
	}
	problems, _ := e.Details["problems"].([]map[string]string)
	var vars []string
	for _, p := range problems {
		vars = append(vars, p["variable"])
	}
	got := strings.Join(vars, ",")
	for _, want := range []string{"STARPATH_LISTEN_ADDR", "STARPATH_DATABASE_URL", "STARPATH_REDIS_URL", "GATEWAY_CORS_ORIGINS",
		"GATEWAY_READ_HEADER_TIMEOUT", "RATE_LIMIT_DEFAULT_BURST", "GATEWAY_MAX_BODY_BYTES", "APPROVAL_TTL_HOURS", "STARPATH_MCP_URL", "CLI_MIN_VERSION", "GATEWAY_APPROVAL_EXPIRY_INTERVAL", "STARPATH_REDIS_PASSWORD_FILE", "STARPATH_OPERATOR_TOKEN_FILE"} {
		if !strings.Contains(got, want) {
			t.Errorf("problems lack %s: %v", want, problems)
		}
	}
}

func TestPort(t *testing.T) {
	for addr, want := range map[string]string{":19480": "19480", "0.0.0.0:8080": "8080", "[::1]:9000": "9000"} {
		if got := Port(addr); got != want {
			t.Errorf("Port(%q) = %q, want %q", addr, got, want)
		}
	}
}
