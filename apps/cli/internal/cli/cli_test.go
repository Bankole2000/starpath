package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/Bankole2000/starpath/packages/contracts"
)

var update = flag.Bool("update", false, "rewrite the golden files in testdata/")

var testBuild = BuildInfo{Version: "1.2.3", Commit: "0123456789abcdef", Date: "2026-12-11T00:00:00Z", Go: "go1.27.5", OS: "linux", Arch: "amd64"}

type result struct {
	code           int
	stdout, stderr string
}

func runCLI(t *testing.T, env Env, extend func(*cobra.Command, *App), args ...string) result {
	t.Helper()
	var out, errOut bytes.Buffer
	env.Args = args
	env.Stdin = strings.NewReader("")
	env.Stdout = &out
	env.Stderr = &errOut
	if env.Build.Version == "" {
		env.Build = testBuild
	}
	code := run(context.Background(), env, extend)
	return result{code: code, stdout: out.String(), stderr: errOut.String()}
}

func starpath(t *testing.T, args ...string) result {
	t.Helper()
	return runCLI(t, Env{}, nil, args...)
}

// oneJSONDocument decodes stdout and fails unless it holds exactly one JSON document.
func oneJSONDocument(t *testing.T, stdout string) any {
	t.Helper()
	dec := json.NewDecoder(strings.NewReader(stdout))
	var v any
	if err := dec.Decode(&v); err != nil {
		t.Fatalf("stdout is not JSON: %v\n%s", err, stdout)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		t.Fatalf("stdout holds more than one JSON document:\n%s", stdout)
	}
	return v
}

// TC-005: version and an invalid command with --json.
func TestVersionJSON(t *testing.T) {
	r := starpath(t, "version", "--json", "--non-interactive")
	if r.code != 0 || r.stderr != "" {
		t.Fatalf("exit %d, stderr %q", r.code, r.stderr)
	}
	v := oneJSONDocument(t, r.stdout).(map[string]any)
	if v["version"] != "1.2.3" || v["commit"] != testBuild.Commit || v["os"] != "linux" {
		t.Fatalf("unexpected version document: %v", v)
	}
}

func TestVersionHuman(t *testing.T) {
	r := starpath(t, "version")
	if r.code != 0 || r.stdout != "starpath 1.2.3 (0123456789ab) linux/amd64 go1.27.5\n" {
		t.Fatalf("exit %d, stdout %q", r.code, r.stdout)
	}
}

func TestUsageErrorsAreOneErrorBodyWithExitCode2(t *testing.T) {
	for _, args := range [][]string{
		{"no-such-command", "--json"},
		{"--json", "version", "extra-arg"},
		{"version", "--no-such-flag", "--json"},
		{"--json", "--timeout", "soon", "version"},
		{"--json", "--verbose", "--quiet", "version"},
		{"--json", "--timeout=-1s", "version"},
		{"--json", "--profile", "prod", "version"},
		{"--json", "completion", "tcsh"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			r := starpath(t, args...)
			if r.code != 2 {
				t.Errorf("exit %d, want 2", r.code)
			}
			if r.stderr != "" {
				t.Errorf("stderr should be empty with --json, got %q", r.stderr)
			}
			doc := oneJSONDocument(t, r.stdout)
			if err := contracts.Validate(contracts.SchemaError, doc); err != nil {
				t.Fatalf("not a valid error body: %v\n%s", err, r.stdout)
			}
			if code := doc.(map[string]any)["error"].(map[string]any)["code"]; code != "USAGE_INVALID" {
				t.Errorf("code %v, want USAGE_INVALID", code)
			}
		})
	}
}

func TestErrorsWithoutJSONGoToStderr(t *testing.T) {
	r := starpath(t, "no-such-command")
	if r.code != 2 || r.stdout != "" {
		t.Fatalf("exit %d, stdout %q", r.code, r.stdout)
	}
	want := "Error: Unknown command \"no-such-command\" for \"starpath\" (USAGE_INVALID)\nRun `starpath --help` to see the commands.\n"
	if r.stderr != want {
		t.Fatalf("stderr:\n%q\nwant\n%q", r.stderr, want)
	}
}

func TestColourOnlyOnATerminalWithoutNoColor(t *testing.T) {
	for _, tc := range []struct {
		name   string
		tty    bool
		noColr string
		want   bool
	}{
		{"pipe", false, "", false},
		{"terminal", true, "", true},
		{"terminal with NO_COLOR", true, "1", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := Env{StderrTTY: tc.tty, Getenv: func(k string) string {
				if k == "NO_COLOR" {
					return tc.noColr
				}
				return ""
			}}
			r := runCLI(t, env, nil, "version", "extra")
			if got := strings.Contains(r.stderr, "\x1b["); got != tc.want {
				t.Fatalf("colour = %v, want %v: %q", got, tc.want, r.stderr)
			}
		})
	}
}

func TestCanPrompt(t *testing.T) {
	for _, tc := range []struct {
		name string
		app  App
		want bool
	}{
		{"terminal", App{Env: Env{StdinTTY: true, StdoutTTY: true}}, true},
		{"piped input", App{Env: Env{StdinTTY: false, StdoutTTY: true}}, false},
		{"non-interactive", App{Env: Env{StdinTTY: true, StdoutTTY: true}, Globals: Globals{NonInteractive: true}}, false},
		{"json", App{Env: Env{StdinTTY: true, StdoutTTY: true}, Globals: Globals{JSON: true}}, false},
	} {
		if got := tc.app.CanPrompt(); got != tc.want {
			t.Errorf("%s: CanPrompt = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestCommandErrorsMapToExitCodes(t *testing.T) {
	extend := func(root *cobra.Command, app *App) {
		root.AddCommand(
			&cobra.Command{Use: "wait", RunE: func(cmd *cobra.Command, _ []string) error {
				<-cmd.Context().Done()
				return cmd.Context().Err()
			}},
			&cobra.Command{Use: "boom", RunE: func(*cobra.Command, []string) error {
				return errors.New("postgres://user:secret@db/x refused")
			}},
			&cobra.Command{Use: "half", RunE: func(*cobra.Command, []string) error {
				if err := app.Out.Result(map[string]bool{"ok": true}, nil); err != nil {
					return err
				}
				return errors.New("after the result")
			}},
		)
	}

	r := runCLI(t, Env{}, extend, "wait", "--timeout", "50ms", "--json")
	if r.code != 6 || !strings.Contains(r.stdout, `"TIMEOUT"`) {
		t.Fatalf("timeout: exit %d, stdout %s", r.code, r.stdout)
	}

	r = runCLI(t, Env{}, extend, "boom", "--json")
	if r.code != 1 || !strings.Contains(r.stdout, `"INTERNAL"`) {
		t.Fatalf("internal: exit %d, stdout %s", r.code, r.stdout)
	}
	if strings.Contains(r.stdout+r.stderr, "secret") {
		t.Fatalf("the cause leaked into the output: %s %s", r.stdout, r.stderr)
	}

	// A command that printed its result and then failed still prints one JSON document.
	r = runCLI(t, Env{}, extend, "half", "--json")
	if r.code != 1 || !strings.Contains(r.stderr, "INTERNAL") {
		t.Fatalf("half: exit %d, stderr %q", r.code, r.stderr)
	}
	oneJSONDocument(t, r.stdout)

	ctx, cancel := context.WithCancel(context.Background())
	var out bytes.Buffer
	go func() { time.Sleep(50 * time.Millisecond); cancel() }()
	code := run(ctx, Env{Args: []string{"wait", "--json"}, Stdout: &out, Stderr: io.Discard, Build: testBuild}, extend)
	if code != 130 || !strings.Contains(out.String(), `"INTERRUPTED"`) {
		t.Fatalf("interrupt: exit %d, stdout %s", code, out.String())
	}
}

func TestCompletion(t *testing.T) {
	for _, shell := range shells {
		r := starpath(t, "completion", shell)
		if r.code != 0 || len(r.stdout) < 100 || r.stderr != "" {
			t.Fatalf("%s: exit %d, %d bytes, stderr %q", shell, r.code, len(r.stdout), r.stderr)
		}
	}
	r := starpath(t, "completion", "bash", "--json")
	doc := oneJSONDocument(t, r.stdout).(map[string]any)
	if doc["shell"] != "bash" || !strings.Contains(doc["script"].(string), "starpath") {
		t.Fatalf("unexpected completion document: %v", doc)
	}
}

func TestDocsListsEveryExitCodeAndCommand(t *testing.T) {
	r := starpath(t, "docs", "--json")
	var d Docs
	if err := json.Unmarshal([]byte(r.stdout), &d); err != nil || r.code != 0 {
		t.Fatalf("exit %d: %v", r.code, err)
	}
	codes := map[int]bool{}
	for _, e := range d.ExitCodes {
		codes[e.Code] = true
	}
	for _, c := range []int{0, 1, 2, 3, 4, 5, 6, 130} {
		if !codes[c] {
			t.Errorf("exit code %d missing", c)
		}
	}
	paths := map[string]bool{}
	for _, c := range d.Commands {
		paths[c.Path] = true
	}
	for _, p := range []string{"starpath", "starpath version", "starpath completion", "starpath docs"} {
		if !paths[p] {
			t.Errorf("command %q missing", p)
		}
	}
	if len(d.GlobalFlags) != 8 {
		t.Errorf("want 8 global flags, got %d", len(d.GlobalFlags))
	}
}

// Golden files: run with -update to rewrite them after an intended change, and review the diff.
func TestGolden(t *testing.T) {
	for _, tc := range []struct {
		file string
		args []string
	}{
		{"help.golden", []string{"--help"}},
		{"version-help.golden", []string{"version", "--help"}},
		{"docs.golden.json", []string{"docs", "--json"}},
		{"docs.golden.txt", []string{"docs"}},
	} {
		t.Run(tc.file, func(t *testing.T) {
			r := starpath(t, tc.args...)
			if r.code != 0 {
				t.Fatalf("exit %d: %s", r.code, r.stderr)
			}
			path := filepath.Join("testdata", tc.file)
			if *update {
				if err := os.WriteFile(path, []byte(r.stdout), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("%v (run go test ./... -update to create it)", err)
			}
			if got := r.stdout; got != strings.ReplaceAll(string(want), "\r\n", "\n") {
				t.Fatalf("%s is out of date (go test ./internal/cli -update, then review the diff):\n%s", tc.file, got)
			}
		})
	}
}
