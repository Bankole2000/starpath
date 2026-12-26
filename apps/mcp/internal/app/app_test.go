package app

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"
)

// The process serves until its context ends, answers `healthcheck`, and exits 0 on SIGTERM.
func TestServeAndHealthcheck(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	ready := make(chan string, 1)
	vars := map[string]string{"STARPATH_LISTEN_ADDR": "127.0.0.1:0", "STARPATH_GATEWAY_URL": "http://127.0.0.1:9"}
	var logs bytes.Buffer
	done := make(chan int, 1)
	go func() {
		done <- Run(ctx, Env{Stdout: &bytes.Buffer{}, Stderr: &logs, Getenv: func(k string) string { return vars[k] },
			Ready: func(addr string) { ready <- addr }})
	}()
	var addr string
	select {
	case addr = <-ready:
	case code := <-done:
		t.Fatalf("exited %d: %s", code, logs.String())
	case <-time.After(10 * time.Second):
		t.Fatal("not ready")
	}
	var out bytes.Buffer
	if code := Run(context.Background(), Env{Args: []string{"healthcheck"}, Stdout: &out, Stderr: &out,
		Getenv: func(k string) string { return map[string]string{"STARPATH_LISTEN_ADDR": addr}[k] }}); code != 0 {
		t.Errorf("healthcheck: exit %d %s", code, out.String())
	}
	cancel()
	if code := <-done; code != 0 {
		t.Errorf("shutdown: exit %d %s", code, logs.String())
	}
}

func TestBadSettingsAndUsage(t *testing.T) {
	var logs bytes.Buffer
	if code := Run(context.Background(), Env{Stdout: &logs, Stderr: &logs, Getenv: func(string) string { return "" }}); code != 2 {
		t.Errorf("no gateway URL: exit %d", code)
	}
	if !strings.Contains(logs.String(), "STARPATH_GATEWAY_URL") {
		t.Errorf("logs %s", logs.String())
	}
	if code := Run(context.Background(), Env{Args: []string{"nope"}, Stdout: &logs, Stderr: &logs, Getenv: func(string) string { return "" }}); code != 2 {
		t.Errorf("usage: exit %d", code)
	}
	if code := Run(context.Background(), Env{Args: []string{"healthcheck"}, Stdout: &logs, Stderr: &logs,
		Getenv: func(string) string { return "127.0.0.1:9" }}); code == 0 {
		t.Error("healthcheck passed with nothing listening")
	}
}
