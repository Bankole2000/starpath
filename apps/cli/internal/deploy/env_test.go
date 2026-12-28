package deploy

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/Bankole2000/starpath/apps/cli/internal/bundle"
	"github.com/Bankole2000/starpath/packages/core/config"
)

func loadConfig(t *testing.T, dir string) *config.Loaded {
	t.Helper()
	loaded, err := config.Load(filepath.Join(dir, ConfigFile), func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	return loaded
}

func readEnv(t *testing.T, dir string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, EnvFile))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// Editing starpath.yaml after init: SyncEnv (run by `up`) writes the new values, keeps the
// settings and the version that were in the file, and changes nothing the second time.
func TestSyncEnvFollowsStarpathYAMLAndKeepsSettings(t *testing.T) {
	dir := t.TempDir()
	if _, err := Init(InitOptions{Dir: dir, Name: "demo", Version: "1.2.3"}); err != nil {
		t.Fatal(err)
	}
	envPath := filepath.Join(dir, EnvFile)
	withSetting := readEnv(t, dir) + "RATE_LIMIT_DEFAULT_RPS=7\n"
	if err := os.WriteFile(envPath, []byte(withSetting), 0o600); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(dir, ConfigFile)
	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	edited := strings.Replace(string(raw), "port: 19480", "port: 19555", 1)
	edited = strings.Replace(edited, "bindAddress: 127.0.0.1", "bindAddress: 10.0.0.5", 1)
	edited = strings.Replace(edited, "  # image: ghcr.io/bankole2000/starpath-gateway:<version>", "  image: example.org/gateway:9", 1)
	if edited == string(raw) {
		t.Fatal("the test's edits didn't apply to starpath.yaml")
	}
	if err := os.WriteFile(cfgPath, []byte(edited), 0o600); err != nil {
		t.Fatal(err)
	}

	changed, err := SyncEnv(dir, loadConfig(t, dir).Config, "9.9.9")
	if err != nil || !changed {
		t.Fatalf("changed %v, %v", changed, err)
	}
	env := readEnv(t, dir)
	for _, want := range []string{
		"STARPATH_GATEWAY_PORT=19555\n", "STARPATH_BIND_ADDRESS=10.0.0.5\n", "STARPATH_GATEWAY_IMAGE=example.org/gateway:9\n",
		"RATE_LIMIT_DEFAULT_RPS=7\n", "STARPATH_VERSION=1.2.3\n", "COMPOSE_PROJECT_NAME=demo\n",
	} {
		if !strings.Contains(env, want) {
			t.Errorf("missing %q:\n%s", want, env)
		}
	}
	if strings.Count(env, "STARPATH_GATEWAY_PORT=") != 1 {
		t.Errorf("the port is written more than once:\n%s", env)
	}
	if changed, err := SyncEnv(dir, loadConfig(t, dir).Config, "9.9.9"); err != nil || changed {
		t.Errorf("a second sync changed the file (%v, %v)", changed, err)
	}
}

// A deployment from before M2 (only the M1 variables): every variable from starpath.yaml is
// added, with the defaults compose.yaml uses, so the running deployment doesn't change.
func TestSyncEnvCompletesAnM1File(t *testing.T) {
	dir := t.TempDir()
	if _, err := Init(InitOptions{Dir: dir, Name: "demo", Version: "1.2.3"}); err != nil {
		t.Fatal(err)
	}
	m1 := "# Written by starpath from starpath.yaml; changes here are overwritten.\n" +
		"COMPOSE_PROJECT_NAME=demo\nSTARPATH_VERSION=0.1.0\nSTARPATH_DATA_DIR='" + filepath.Join(dir, "data") + "'\nSTARPATH_LOG_LEVEL=info\n"
	if err := os.WriteFile(filepath.Join(dir, EnvFile), []byte(m1), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := SyncEnv(dir, loadConfig(t, dir).Config, "1.2.3"); err != nil {
		t.Fatal(err)
	}
	env := readEnv(t, dir)
	if !strings.HasPrefix(env, m1) {
		t.Errorf("the M1 lines changed:\n%s", env)
	}
	for _, want := range []string{"STARPATH_BIND_ADDRESS=127.0.0.1\n", "STARPATH_GATEWAY_PORT=19480\n", "GATEWAY_CORS_ORIGINS=http://127.0.0.1:19483\n"} {
		if !strings.Contains(env, want) {
			t.Errorf("missing %q:\n%s", want, env)
		}
	}
}

// The template init writes documents every variable compose.yaml reads, and every
// variable that comes from starpath.yaml.
func TestTheTemplateListsEveryVariable(t *testing.T) {
	b := bundle.Files()
	example, err := fs.ReadFile(b, EnvExampleFile)
	if err != nil {
		t.Fatal(err)
	}
	compose, err := fs.ReadFile(b, ComposeFile)
	if err != nil {
		t.Fatal(err)
	}
	documented := map[string]bool{}
	for _, m := range regexp.MustCompile(`(?m)^#? ?([A-Z][A-Z0-9_]+)=`).FindAllStringSubmatch(string(example), -1) {
		documented[m[1]] = true
	}
	var names []string
	for _, m := range regexp.MustCompile(`\$\{([A-Z][A-Z0-9_]+)`).FindAllStringSubmatch(string(compose), -1) {
		names = append(names, m[1])
	}
	dir := t.TempDir()
	if _, err := Init(InitOptions{Dir: dir, Name: "demo"}); err != nil {
		t.Fatal(err)
	}
	for _, v := range ConfigVars(dir, loadConfig(t, dir).Config) {
		names = append(names, v.Name)
	}
	for _, n := range names {
		if !documented[n] {
			t.Errorf("%s is not in %s", n, EnvExampleFile)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, EnvExampleFile)); err != nil {
		t.Errorf("init didn't write the template: %v", err)
	}
}

func TestEnvValuesThatCantBeWrittenAreRefused(t *testing.T) {
	if err := checkEnvValues([]EnvVar{{"STARPATH_DATA_DIR", "/srv/it's"}}); err == nil {
		t.Error("a single quote was accepted")
	}
	if got := envLine("STARPATH_DATA_DIR", `C:\deploy\data`); got != `STARPATH_DATA_DIR='C:\deploy\data'`+"\n" {
		t.Errorf("a Windows path: %q", got)
	}
	// A Linux or macOS path needs no quotes, but the data folder is always quoted.
	if got := envLine("STARPATH_DATA_DIR", "/srv/starpath/data"); got != "STARPATH_DATA_DIR='/srv/starpath/data'\n" {
		t.Errorf("a Unix path: %q", got)
	}
	if got := envLine("STARPATH_GATEWAY_PORT", "19480"); got != "STARPATH_GATEWAY_PORT=19480\n" {
		t.Errorf("a plain value: %q", got)
	}
}

// The gateway runs as the user who owns secrets/ (mode 0600): up writes that user's IDs,
// except on Windows, where Compose uses the image's own user.
func TestConfigVarsCarryTheHostUser(t *testing.T) {
	dir := t.TempDir()
	if _, err := Init(InitOptions{Dir: dir, Name: "demo"}); err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, v := range ConfigVars(dir, loadConfig(t, dir).Config) {
		got[v.Name] = v.Value
	}
	uid, gid := strconv.Itoa(os.Getuid()), strconv.Itoa(os.Getgid())
	if runtime.GOOS == "windows" {
		uid, gid = "", ""
	}
	if got["STARPATH_UID"] != uid || got["STARPATH_GID"] != gid {
		t.Errorf("STARPATH_UID=%q STARPATH_GID=%q, want %q and %q", got["STARPATH_UID"], got["STARPATH_GID"], uid, gid)
	}
}
