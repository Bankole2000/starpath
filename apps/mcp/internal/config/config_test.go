package config

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Bankole2000/starpath/packages/contracts/gen"
	"github.com/Bankole2000/starpath/packages/core/errs"
)

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestLoadDefaults(t *testing.T) {
	s, err := Load(env(map[string]string{"STARPATH_GATEWAY_URL": "http://gateway:19480"}))
	if err != nil {
		t.Fatal(err)
	}
	if s.ListenAddr != ":19481" || s.GatewayTimeout != 30*time.Second || s.ReadHeaderTimeout != 10*time.Second ||
		s.ShutdownTimeout != 10*time.Second || s.LogLevel != "info" {
		t.Errorf("defaults %+v", s)
	}
}

func TestLoadListsEveryProblem(t *testing.T) {
	_, err := Load(env(map[string]string{
		"STARPATH_LISTEN_ADDR": "nowhere", "STARPATH_GATEWAY_URL": "gateway:19480",
		"MCP_GATEWAY_TIMEOUT": "soon", "MCP_SHUTDOWN_TIMEOUT": "-1s",
	}))
	if !errs.Is(err, gen.ErrConfigInvalid) {
		t.Fatalf("got %v", err)
	}
	var e *errs.Error
	if !errors.As(err, &e) {
		t.Fatal(err)
	}
	var vars []string
	for _, p := range e.Details["problems"].([]map[string]string) {
		vars = append(vars, p["variable"])
	}
	got := strings.Join(vars, ",")
	for _, want := range []string{"STARPATH_LISTEN_ADDR", "STARPATH_GATEWAY_URL", "MCP_GATEWAY_TIMEOUT", "MCP_SHUTDOWN_TIMEOUT"} {
		if !strings.Contains(got, want) {
			t.Errorf("problems lack %s: %s", want, got)
		}
	}
	if _, err := Load(env(nil)); !errs.Is(err, gen.ErrConfigInvalid) {
		t.Error("a missing gateway URL was accepted")
	}
}
