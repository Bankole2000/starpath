package deploy

import (
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"github.com/Bankole2000/starpath/packages/contracts"
	"github.com/Bankole2000/starpath/packages/contracts/gen"
	"github.com/Bankole2000/starpath/packages/core/config"
	"github.com/Bankole2000/starpath/packages/core/errs"
)

var hexSecret = regexp.MustCompile(`^[0-9a-f]{64}$`)

// operatorToken is an operator credential as the M2 wave contract defines it.
var operatorToken = regexp.MustCompile(`^sp_op_[a-z0-9]{8}_[A-Za-z0-9_-]{43}$`)

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func validResult(t *testing.T, res gen.InitResult) {
	t.Helper()
	if err := contracts.Validate(contracts.SchemaInitResult, toDoc(t, res)); err != nil {
		t.Fatal(err)
	}
}

// TC-001 (first part): init writes starpath.yaml, compose.yaml and secrets/ (mode 0600).
func TestInitWritesADeployment(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "new", "deployment")
	res, err := Init(InitOptions{Dir: dir, Name: "demo", Version: "1.2.3"})
	if err != nil {
		t.Fatal(err)
	}
	validResult(t, res)

	want := []string{"starpath.yaml", ".env", ".env.example", "compose.yaml", "images/postgis/Dockerfile", "images/postgis/initdb-postgis.sql", "secrets/operator_token", "secrets/postgres_password", "secrets/redis_password"}
	var got []string
	for _, f := range res.Files {
		got = append(got, f.Path)
		if f.Action != gen.InitResultFilesElemActionCreated {
			t.Errorf("%s: %s, want created", f.Path, f.Action)
		}
	}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Fatalf("files %v, want %v", got, want)
	}

	loaded, err := config.Load(filepath.Join(dir, "starpath.yaml"), func(string) string { return "" })
	if err != nil {
		t.Fatalf("the written starpath.yaml is invalid: %v", err)
	}
	if loaded.Config.Deployment.Name != "demo" {
		t.Errorf("deployment.name = %q", loaded.Config.Deployment.Name)
	}

	for _, name := range Secrets {
		path := filepath.Join(dir, "secrets", name)
		pattern := hexSecret
		if name == OperatorTokenSecret {
			pattern = operatorToken
		}
		if s := read(t, path); !pattern.MatchString(s) {
			t.Errorf("%s doesn't match %s without a line ending: %q", name, pattern, s)
		}
		if runtime.GOOS != "windows" {
			if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
				t.Errorf("%s has mode %v, want 0600", name, info.Mode().Perm())
			}
			if info, _ := os.Stat(filepath.Dir(path)); info.Mode().Perm() != 0o700 {
				t.Errorf("secrets/ has mode %v, want 0700", info.Mode().Perm())
			}
		}
	}
	if read(t, filepath.Join(dir, "secrets", "postgres_password")) == read(t, filepath.Join(dir, "secrets", "redis_password")) {
		t.Error("the two passwords are the same")
	}

	env := read(t, filepath.Join(dir, ".env"))
	for _, line := range []string{"COMPOSE_PROJECT_NAME=demo", "STARPATH_VERSION=1.2.3", "STARPATH_DATA_DIR='" + res.DataDir + "'", "STARPATH_LOG_LEVEL=info"} {
		if !strings.Contains(env, line+"\n") {
			t.Errorf(".env lacks %q:\n%s", line, env)
		}
	}
	if res.DataDir != filepath.Join(res.Directory, "data") {
		t.Errorf("dataDir %s", res.DataDir)
	}
	if info, err := os.Stat(res.DataDir); err != nil || !info.IsDir() {
		t.Errorf("the data folder was not created: %v", err)
	}
	if read(t, filepath.Join(dir, "compose.yaml")) == "" {
		t.Error("compose.yaml is empty")
	}
}

// TC-001 (second part): a second init refuses without --force.
func TestInitRefusesToOverwriteWithoutForce(t *testing.T) {
	dir := t.TempDir()
	if _, err := Init(InitOptions{Dir: dir}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "starpath.yaml"), []byte("# edited\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := Init(InitOptions{Dir: dir})
	if !errs.Is(err, gen.ErrDeploymentExists) {
		t.Fatalf("want DEPLOYMENT_EXISTS, got %v", err)
	}
	if read(t, filepath.Join(dir, "starpath.yaml")) != "# edited\n" {
		t.Fatal("the refused init changed starpath.yaml")
	}
}

func TestForceRewritesFilesButKeepsSecrets(t *testing.T) {
	dir := t.TempDir()
	if _, err := Init(InitOptions{Dir: dir}); err != nil {
		t.Fatal(err)
	}
	pw := read(t, filepath.Join(dir, "secrets", "postgres_password"))
	res, err := Init(InitOptions{Dir: dir, Name: "renamed", Force: true})
	if err != nil {
		t.Fatal(err)
	}
	validResult(t, res)
	actions := map[string]gen.InitResultFilesElemAction{}
	for _, f := range res.Files {
		actions[f.Path] = f.Action
	}
	if actions["starpath.yaml"] != gen.InitResultFilesElemActionOverwritten || actions["secrets/postgres_password"] != gen.InitResultFilesElemActionKept {
		t.Fatalf("actions %v", actions)
	}
	if read(t, filepath.Join(dir, "secrets", "postgres_password")) != pw {
		t.Fatal("--force replaced an existing secret")
	}
	if !strings.Contains(read(t, filepath.Join(dir, "starpath.yaml")), "name: renamed") {
		t.Fatal("--force didn't rewrite starpath.yaml")
	}
}

func TestDryRunWritesNothing(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "d")
	res, err := Init(InitOptions{Dir: dir, DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	validResult(t, res)
	if !res.DryRun || len(res.Files) == 0 {
		t.Fatalf("result %+v", res)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("dry run created the folder: %v", err)
	}
}

func TestInvalidNameIsAUsageError(t *testing.T) {
	for _, name := range []string{"Demo", "1demo", "has space", strings.Repeat("a", 64)} {
		if _, err := Init(InitOptions{Dir: t.TempDir(), Name: name}); !errs.Is(err, gen.ErrUsageInvalid) {
			t.Errorf("%q: want USAGE_INVALID, got %v", name, err)
		}
	}
}

func TestOperatorTokensAreUnique(t *testing.T) {
	a, err := NewOperatorToken()
	if err != nil {
		t.Fatal(err)
	}
	b, _ := NewOperatorToken()
	if !operatorToken.MatchString(a) || a == b || a[6:14] == b[6:14] {
		t.Errorf("tokens %q and %q", a, b)
	}
}

// An M1 deployment (no operator_token) gains one, and nothing else changes.
func TestEnsureOperatorTokenAddsOnlyTheMissingToken(t *testing.T) {
	dir := t.TempDir()
	if _, err := Init(InitOptions{Dir: dir, Name: "m1", Version: "0.1.0"}); err != nil {
		t.Fatal(err)
	}
	tokenPath := filepath.Join(dir, "secrets", OperatorTokenSecret)
	if err := os.Remove(tokenPath); err != nil {
		t.Fatal(err)
	}
	before := snapshot(t, dir)

	written, err := EnsureOperatorToken(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(written) != 1 || written[0] != "secrets/operator_token" {
		t.Fatalf("written %v", written)
	}
	token := read(t, tokenPath)
	if !operatorToken.MatchString(token) {
		t.Errorf("token %q", token)
	}
	if runtime.GOOS != "windows" {
		if info, _ := os.Stat(tokenPath); info.Mode().Perm() != 0o600 {
			t.Errorf("mode %v, want 0600", info.Mode().Perm())
		}
	}
	after := snapshot(t, dir)
	delete(after, "secrets/operator_token")
	if len(after) != len(before) {
		t.Errorf("files before %d, after %d (besides the token)", len(before), len(after))
	}
	for path, content := range before {
		if after[path] != content {
			t.Errorf("%s changed", path)
		}
	}

	// Run again, or on a deployment that has one: the existing token is never replaced.
	written, err = EnsureOperatorToken(dir)
	if err != nil || len(written) != 0 || read(t, tokenPath) != token {
		t.Errorf("second run wrote %v (%v) or replaced the token", written, err)
	}
	// Missing passwords are not recreated.
	if err := os.Remove(filepath.Join(dir, "secrets", "redis_password")); err != nil {
		t.Fatal(err)
	}
	if written, _ := EnsureOperatorToken(dir); len(written) != 0 {
		t.Errorf("wrote %v", written)
	}
}

// snapshot is every file under dir by its slash path.
func snapshot(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(dir, path)
		out[filepath.ToSlash(rel)] = read(t, path)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}
