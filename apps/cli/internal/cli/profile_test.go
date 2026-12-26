package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Bankole2000/starpath/apps/cli/internal/remote"
	"github.com/Bankole2000/starpath/packages/contracts"
)

// memStore is a fake OS credential store.
type memStore map[string]string

func (m memStore) Get(p string) (string, error) {
	v, ok := m[p]
	if !ok {
		return "", remote.ErrNoCredential
	}
	return v, nil
}
func (m memStore) Set(p, c string) error { m[p] = c; return nil }
func (m memStore) Delete(p string) error { delete(m, p); return nil }

const testCred = "sp_op_k3x9q2ab_ZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZ"

// fakeGateway answers /v1/meta and /v1/whoami for testCred, and 401 for anything else.
func fakeGateway(t *testing.T) (*httptest.Server, *[]*http.Request) {
	t.Helper()
	var seen []*http.Request
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.Clone(context.Background()))
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/v1/meta":
			_, _ = w.Write([]byte(`{"apiVersion":"v1","serverVersion":"9.0.0","minimumCliVersion":"9.0.0"}`))
		case r.URL.Path == "/v1/whoami" && r.Header.Get("Authorization") == "Bearer "+testCred:
			_, _ = w.Write([]byte(`{"principalType":"operator","principalId":"00000000-0000-0000-0000-000000000001",` +
				`"scopes":["health:read","approvals:decide"],"credential":{"id":"0b9d2a64-6f3e-4c1a-9e7d-2f6b8c1d3e5a","prefix":"k3x9q2ab"}}`))
		default:
			w.Header().Set("WWW-Authenticate", "Bearer")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"code":"AUTH_UNAUTHENTICATED","message":"The request has no valid credential."}}`))
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &seen
}

type profileEnv struct {
	store      memStore
	userConfig string
}

func newProfileEnv(t *testing.T) profileEnv {
	return profileEnv{store: memStore{}, userConfig: filepath.Join(t.TempDir(), "starpath", "config.yaml")}
}

// profile runs the CLI with the fake store, the test's user config file and stdin.
func (p profileEnv) run(t *testing.T, stdin string, args ...string) result {
	t.Helper()
	var out, errOut bytes.Buffer
	env := Env{
		Args: args, Stdin: strings.NewReader(stdin), Stdout: &out, Stderr: &errOut, Build: testBuild,
		Credentials: p.store,
		Getenv:      func(k string) string { return map[string]string{remote.UserConfigVar: p.userConfig}[k] },
	}
	code := run(context.Background(), env, nil)
	return result{code: code, stdout: out.String(), stderr: errOut.String()}
}

func validProfileDoc(t *testing.T, schema string, r result) map[string]any {
	t.Helper()
	doc := oneJSONDocument(t, r.stdout)
	if err := contracts.Validate(schema, doc); err != nil {
		t.Fatalf("not a %s document: %v\n%s", schema, err, r.stdout)
	}
	return doc.(map[string]any)
}

// TC-025: add a profile with a credential, use it, list it, inspect the profile file.
func TestProfileAddUseListRemove(t *testing.T) {
	gw, seen := fakeGateway(t)
	p := newProfileEnv(t)

	r := p.run(t, testCred+"\n", "profile", "add", "staging", "--url", gw.URL+"/", "--json")
	if r.code != 0 {
		t.Fatalf("add: exit %d\n%s\n%s", r.code, r.stdout, r.stderr)
	}
	doc := validProfileDoc(t, contracts.SchemaProfile, r)
	if doc["name"] != "staging" || doc["url"] != gw.URL || doc["current"] != false {
		t.Errorf("add result %v", doc)
	}
	if who, _ := doc["whoami"].(map[string]any); who["principalType"] != "operator" {
		t.Errorf("whoami %v", doc["whoami"])
	}
	if p.store["staging"] != testCred {
		t.Errorf("the credential isn't in the store: %v", p.store)
	}
	if !strings.Contains(r.stderr, "older than the gateway supports") {
		t.Errorf("no version warning on stderr: %q", r.stderr)
	}
	// The commands reached the named gateway, as the CLI.
	if len(*seen) != 2 || (*seen)[1].URL.Path != "/v1/whoami" || (*seen)[1].Header.Get("X-Starpath-Interface") != "cli" {
		t.Errorf("gateway requests: %d", len(*seen))
	}

	if r := p.run(t, "", "profile", "use", "staging", "--json"); r.code != 0 || validProfileDoc(t, contracts.SchemaProfile, r)["current"] != true {
		t.Fatalf("use: exit %d %s %s", r.code, r.stdout, r.stderr)
	}
	r = p.run(t, "", "profile", "list", "--json")
	list := validProfileDoc(t, contracts.SchemaProfileList, r)
	profiles, _ := list["profiles"].([]any)
	if len(profiles) != 1 || profiles[0].(map[string]any)["current"] != true {
		t.Errorf("list %v", list)
	}
	if r := p.run(t, "", "profile", "list"); r.code != 0 || !strings.Contains(r.stdout, "staging") || !strings.Contains(r.stdout, "yes") {
		t.Errorf("human list: %q", r.stdout)
	}

	// The profile file holds the URL and never the credential.
	file, err := os.ReadFile(p.userConfig)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(file), gw.URL) || strings.Contains(string(file), "sp_") || strings.Contains(string(file), testCred[15:]) {
		t.Errorf("profile file:\n%s", file)
	}
	// Neither does any output.
	if strings.Contains(r.stdout+r.stderr, testCred[15:]) {
		t.Error("the credential appears in the output")
	}

	r = p.run(t, "", "profile", "remove", "staging", "--json")
	if r.code != 0 || validProfileDoc(t, contracts.SchemaProfile, r)["name"] != "staging" {
		t.Fatalf("remove: exit %d %s", r.code, r.stderr)
	}
	if _, ok := p.store["staging"]; ok {
		t.Error("remove left the credential in the store")
	}
	r = p.run(t, "", "profile", "list", "--json")
	if got := validProfileDoc(t, contracts.SchemaProfileList, r)["profiles"].([]any); len(got) != 0 {
		t.Errorf("after remove: %v", got)
	}
}

func TestProfileAddRefusals(t *testing.T) {
	gw, _ := fakeGateway(t)
	p := newProfileEnv(t)
	for name, tc := range map[string]struct {
		stdin string
		args  []string
		code  int
	}{
		"no --url":              {testCred, []string{"profile", "add", "staging"}, 2},
		"a bad name":            {testCred, []string{"profile", "add", "Staging", "--url", gw.URL}, 2},
		"a bad URL":             {testCred, []string{"profile", "add", "staging", "--url", "staging.example.com"}, 2},
		"no credential":         {"", []string{"profile", "add", "staging", "--url", gw.URL}, 2},
		"not a credential":      {"hunter2", []string{"profile", "add", "staging", "--url", gw.URL}, 2},
		"a wrong credential":    {strings.Replace(testCred, "ZZZZ", "YYYY", 1), []string{"profile", "add", "staging", "--url", gw.URL}, 1},
		"no credential flag":    {testCred, []string{"profile", "add", "staging", "--url", gw.URL, "--credential", testCred}, 2},
		"--profile on profiles": {testCred, []string{"profile", "add", "staging", "--url", gw.URL, "--profile", "x"}, 2},
	} {
		r := p.run(t, tc.stdin, append(tc.args, "--json")...)
		if r.code != tc.code {
			t.Errorf("%s: exit %d, want %d\n%s", name, r.code, tc.code, r.stdout)
		}
		if strings.Contains(r.stdout+r.stderr, testCred[15:]) {
			t.Errorf("%s: the credential appears in the output", name)
		}
	}
	if len(p.store) != 0 {
		t.Errorf("a refused add stored %v", p.store)
	}
	if _, err := os.Stat(p.userConfig); !os.IsNotExist(err) {
		t.Errorf("a refused add wrote the profile file: %v", err)
	}
}

func TestProfileAddDryRunNoCheckAndForce(t *testing.T) {
	p := newProfileEnv(t)
	// --no-check: nothing listens at this URL.
	if r := p.run(t, testCred, "profile", "add", "offline", "--url", "http://127.0.0.1:9", "--no-check", "--dry-run", "--json"); r.code != 0 {
		t.Fatalf("dry run: exit %d %s", r.code, r.stdout)
	}
	if len(p.store) != 0 {
		t.Error("--dry-run stored the credential")
	}
	if r := p.run(t, testCred, "profile", "add", "offline", "--url", "http://127.0.0.1:9", "--no-check"); r.code != 0 {
		t.Fatalf("add: exit %d %s", r.code, r.stderr)
	}
	if r := p.run(t, testCred, "profile", "add", "offline", "--url", "http://127.0.0.1:10", "--no-check"); r.code != 2 {
		t.Errorf("adding it again without --force: exit %d", r.code)
	}
	if r := p.run(t, testCred, "profile", "add", "offline", "--url", "http://127.0.0.1:10", "--no-check", "--force", "--json"); r.code != 0 {
		t.Errorf("--force: exit %d", r.code)
	}
	// Without --no-check, an unreachable gateway is DEPENDENCY_UNAVAILABLE (exit 4).
	if r := p.run(t, testCred, "profile", "add", "down", "--url", "http://127.0.0.1:9", "--json"); r.code != 4 {
		t.Errorf("unreachable: exit %d %s", r.code, r.stdout)
	}
	for _, args := range [][]string{{"profile", "use", "nope"}, {"profile", "remove", "nope"}} {
		if r := p.run(t, "", args...); r.code != 2 {
			t.Errorf("%v: exit %d", args, r.code)
		}
	}
}

func TestTheCredentialPromptIsUsedOnATerminal(t *testing.T) {
	gw, _ := fakeGateway(t)
	p := newProfileEnv(t)
	var asked string
	var out, errOut bytes.Buffer
	env := Env{
		Args:     []string{"profile", "add", "tty", "--url", gw.URL},
		Stdin:    strings.NewReader("not this"),
		Stdout:   &out,
		Stderr:   &errOut,
		StdinTTY: true, StdoutTTY: true,
		Build:       testBuild,
		Credentials: p.store,
		Getenv:      func(k string) string { return map[string]string{remote.UserConfigVar: p.userConfig}[k] },
		ReadSecret:  func(prompt string) (string, error) { asked = prompt; return testCred, nil },
	}
	if code := run(context.Background(), env, nil); code != 0 {
		t.Fatalf("exit %d %s", code, errOut.String())
	}
	if !strings.Contains(asked, "tty") || p.store["tty"] != testCred {
		t.Errorf("prompt %q, store %v", asked, p.store)
	}
}

func TestLocalCommandsRefuseProfile(t *testing.T) {
	r := starpath(t, "status", "--profile", "staging", "--json")
	if r.code != 2 {
		t.Fatalf("exit %d", r.code)
	}
	var body struct {
		Error struct{ Code, Message string } `json:"error"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &body); err != nil || body.Error.Code != "USAGE_INVALID" ||
		!strings.Contains(body.Error.Message, "--profile") {
		t.Errorf("stdout %s", r.stdout)
	}
}

// An M1 deployment (made before operator_token existed) gains it on `up`, and nothing else
// in the folder changes.
func TestUpWritesAMissingOperatorToken(t *testing.T) {
	cfg := newDeployment(t)
	dir := filepath.Dir(cfg)
	token := filepath.Join(dir, "secrets", "operator_token")
	if err := os.Remove(token); err != nil {
		t.Fatal(err)
	}
	r := lifecycle(t, healthyDocker(), "up", "--config", cfg)
	if r.code != 0 {
		t.Fatalf("exit %d\n%s", r.code, r.stderr)
	}
	b, err := os.ReadFile(token)
	if err != nil || !strings.HasPrefix(string(b), "sp_op_") {
		t.Fatalf("token %q, %v", b, err)
	}
	if !strings.Contains(r.stderr, "secrets/operator_token") {
		t.Errorf("up didn't say it wrote the token: %q", r.stderr)
	}
	// A second up keeps it.
	if r := lifecycle(t, healthyDocker(), "up", "--config", cfg); r.code != 0 {
		t.Fatalf("second up: exit %d", r.code)
	}
	if again, _ := os.ReadFile(token); string(again) != string(b) {
		t.Error("the second up replaced the token")
	}
}

// A credential typed on a terminal is never read with echo: --json and redirected stdout
// still use the hidden prompt, and --non-interactive refuses without reading.
func TestATerminalCredentialIsNeverEchoed(t *testing.T) {
	gw, _ := fakeGateway(t)
	for name, tc := range map[string]struct {
		args      []string
		stdoutTTY bool
		wantCode  int
		wantAsked bool
	}{
		"--json":            {[]string{"--json"}, true, 0, true},
		"redirected stdout": {nil, false, 0, true},
		"--non-interactive": {[]string{"--non-interactive"}, true, 2, false},
	} {
		p := newProfileEnv(t)
		asked := false
		var out, errOut bytes.Buffer
		env := Env{
			Args:     append([]string{"profile", "add", "tty", "--url", gw.URL}, tc.args...),
			Stdin:    strings.NewReader(testCred + "\n"),
			Stdout:   &out,
			Stderr:   &errOut,
			StdinTTY: true, StdoutTTY: tc.stdoutTTY,
			Build:       testBuild,
			Credentials: p.store,
			Getenv:      func(k string) string { return map[string]string{remote.UserConfigVar: p.userConfig}[k] },
			ReadSecret:  func(string) (string, error) { asked = true; return testCred, nil },
		}
		code := run(context.Background(), env, nil)
		if code != tc.wantCode || asked != tc.wantAsked {
			t.Errorf("%s: exit %d, prompted %v; want exit %d, prompted %v\n%s", name, code, asked, tc.wantCode, tc.wantAsked, errOut.String())
		}
		if tc.wantCode != 0 && len(p.store) != 0 {
			t.Errorf("%s: stored %v", name, p.store)
		}
	}
}

// hookStore runs onSet before each Set.
type hookStore struct {
	memStore
	onSet func()
}

func (h hookStore) Set(p, c string) error { h.onSet(); return h.memStore.Set(p, c) }

func TestAFailedForceKeepsTheOldCredential(t *testing.T) {
	p := newProfileEnv(t)
	if r := p.run(t, testCred, "profile", "add", "kept", "--url", "http://127.0.0.1:9", "--no-check"); r.code != 0 {
		t.Fatalf("add: exit %d %s", r.code, r.stderr)
	}
	// Saving fails: a non-empty folder now stands where the file was.
	h := hookStore{memStore: p.store, onSet: func() {
		_ = os.Remove(p.userConfig)
		_ = os.MkdirAll(filepath.Join(p.userConfig, "x"), 0o700)
	}}
	newCred := strings.Replace(testCred, "k3x9q2ab", "newnew00", 1)
	var out, errOut bytes.Buffer
	env := Env{
		Args:  []string{"profile", "add", "kept", "--url", "http://127.0.0.1:10", "--no-check", "--force"},
		Stdin: strings.NewReader(newCred), Stdout: &out, Stderr: &errOut, Build: testBuild,
		Credentials: h,
		Getenv:      func(k string) string { return map[string]string{remote.UserConfigVar: p.userConfig}[k] },
	}
	if code := run(context.Background(), env, nil); code == 0 {
		t.Fatal("the save didn't fail")
	}
	if p.store["kept"] != testCred {
		t.Errorf("after the failed save the store has %q, want the old credential", p.store["kept"])
	}
}

func TestPlainHTTPToAnotherHostWarns(t *testing.T) {
	p := newProfileEnv(t)
	r := p.run(t, testCred, "profile", "add", "clear", "--url", "http://starpath.example.com", "--no-check")
	if r.code != 0 || !strings.Contains(r.stderr, "unencrypted") {
		t.Errorf("exit %d, stderr %q: want a warning", r.code, r.stderr)
	}
	if r := p.run(t, testCred, "profile", "add", "loop", "--url", "http://127.0.0.1:9", "--no-check"); strings.Contains(r.stderr, "unencrypted") {
		t.Errorf("loopback warned: %q", r.stderr)
	}
}
