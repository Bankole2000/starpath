package remote

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Bankole2000/starpath/apps/cli/internal/deploy"
	"github.com/Bankole2000/starpath/packages/contracts"
	"github.com/Bankole2000/starpath/packages/contracts/gen"
	"github.com/Bankole2000/starpath/packages/core/errs"
)

// fakeStore is an in-memory credential store.
type fakeStore map[string]string

func (f fakeStore) Get(p string) (string, error) {
	v, ok := f[p]
	if !ok {
		return "", ErrNoCredential
	}
	return v, nil
}
func (f fakeStore) Set(p, c string) error { f[p] = c; return nil }
func (f fakeStore) Delete(p string) error { delete(f, p); return nil }

const stagingCred = "sp_app_k3x9q2ab_AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"

func noEnv(string) string { return "" }

func TestProfilesRoundTripWithoutCredentials(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "config.yaml")
	p, err := LoadProfiles(path)
	if err != nil || len(p.Profiles) != 0 {
		t.Fatalf("a missing file: %+v, %v", p, err)
	}
	p.Profiles["staging"] = ProfileEntry{URL: "https://staging.example.com"}
	p.Profiles["prod"] = ProfileEntry{URL: "https://example.com"}
	p.Current = "staging"
	if err := p.Save(path); err != nil {
		t.Fatal(err)
	}
	back, err := LoadProfiles(path)
	if err != nil || back.Current != "staging" || back.Profiles["prod"].URL != "https://example.com" {
		t.Fatalf("round trip: %+v, %v", back, err)
	}
	list := back.List()
	if len(list.Profiles) != 2 || list.Profiles[0].Name != "prod" || !list.Profiles[1].Current {
		t.Errorf("list: %+v", list)
	}
	if err := contracts.Validate(contracts.SchemaProfileList, toAny(t, list)); err != nil {
		t.Errorf("profile-list.v1.json: %v", err)
	}
	if runtime.GOOS != "windows" {
		if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0o600 {
			t.Errorf("mode %v, %v; want 0600", fi.Mode().Perm(), err)
		}
	}
	if err := os.WriteFile(path, []byte("profiles: [not, a, map"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadProfiles(path); !errs.Is(err, gen.ErrConfigInvalid) {
		t.Errorf("a broken file: %v", err)
	}
}

func TestNamesAndURLs(t *testing.T) {
	for _, ok := range []string{"staging", "prod-2", "a"} {
		if err := CheckName(ok); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
	for _, bad := range []string{"", "Staging", "2prod", "has space", strings.Repeat("a", 64)} {
		if err := CheckName(bad); !errs.Is(err, gen.ErrUsageInvalid) {
			t.Errorf("%q: %v", bad, err)
		}
	}
	if u, err := NormalizeURL(" https://starpath.example.com/ "); err != nil || u != "https://starpath.example.com" {
		t.Errorf("normalize: %q, %v", u, err)
	}
	for _, bad := range []string{"starpath.example.com", "ftp://x", "https://user:pass@x.example.com", "https://x.example.com/?token=1", "https://"} {
		if _, err := NormalizeURL(bad); !errs.Is(err, gen.ErrUsageInvalid) {
			t.Errorf("%q: %v", bad, err)
		}
	}
}

// deployment writes a deployment folder with `starpath init` and returns its starpath.yaml.
func deployment(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if _, err := deploy.Init(deploy.InitOptions{Dir: dir, Name: "local", Version: "1.2.3"}); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(dir, "starpath.yaml")
}

func TestResolveChoosesTheProfileTheFolderOrTheCurrentProfile(t *testing.T) {
	userConfig := filepath.Join(t.TempDir(), "config.yaml")
	p := Profiles{Current: "staging", Profiles: map[string]ProfileEntry{
		"staging": {URL: "https://staging.example.com"}, "prod": {URL: "https://example.com"},
	}}
	if err := p.Save(userConfig); err != nil {
		t.Fatal(err)
	}
	store := fakeStore{"staging": stagingCred, "prod": strings.Replace(stagingCred, "k3x9q2ab", "prodprod", 1)}
	cfg := deployment(t)
	token, err := os.ReadFile(filepath.Join(filepath.Dir(cfg), "secrets", "operator_token"))
	if err != nil {
		t.Fatal(err)
	}
	nowhere := filepath.Join(t.TempDir(), "starpath.yaml")

	for name, tc := range map[string]struct {
		o        ResolveOptions
		profile  string
		url      string
		credFrom string
	}{
		"--profile wins over the folder": {ResolveOptions{Profile: "prod", ConfigPath: cfg}, "prod", "https://example.com", "prod"},
		"the deployment folder":          {ResolveOptions{ConfigPath: cfg}, LocalProfile, "http://127.0.0.1:19480", "token"},
		"the current profile elsewhere":  {ResolveOptions{ConfigPath: nowhere}, "staging", "https://staging.example.com", "staging"},
	} {
		tc.o.UserConfig, tc.o.Store, tc.o.Getenv = userConfig, store, noEnv
		got, err := Resolve(tc.o)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		want := store[tc.credFrom]
		if tc.credFrom == "token" {
			want = string(token)
		}
		if got.Profile != tc.profile || got.URL != tc.url || got.Credential != want {
			t.Errorf("%s: got %s %s", name, got.Profile, got.URL)
		}
	}

	_, err = Resolve(ResolveOptions{Profile: "missing", ConfigPath: nowhere, UserConfig: userConfig, Store: store, Getenv: noEnv})
	if !errs.Is(err, gen.ErrUsageInvalid) {
		t.Errorf("an unknown profile: %v", err)
	}
	delete(store, "prod")
	_, err = Resolve(ResolveOptions{Profile: "prod", ConfigPath: nowhere, UserConfig: userConfig, Store: store, Getenv: noEnv})
	if !errs.Is(err, gen.ErrAuthUnauthenticated) {
		t.Errorf("a profile without a stored credential: %v", err)
	}
	_, err = Resolve(ResolveOptions{ConfigPath: nowhere, UserConfig: filepath.Join(t.TempDir(), "none.yaml"), Store: store, Getenv: noEnv})
	if !errs.Is(err, gen.ErrConfigNotFound) {
		t.Errorf("no folder and no current profile: %v", err)
	}
}

func TestTheLocalTargetFollowsStarpathYAML(t *testing.T) {
	cfg := deployment(t)
	raw, err := os.ReadFile(cfg)
	if err != nil {
		t.Fatal(err)
	}
	custom := strings.Replace(strings.Replace(string(raw), "bindAddress: 127.0.0.1", "bindAddress: 10.0.0.5", 1), "port: 19480", "port: 8443", 1)
	if custom == string(raw) {
		t.Fatal("the example starpath.yaml has no bindAddress or gateway port line")
	}
	if err := os.WriteFile(cfg, []byte(custom), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := Local(cfg, noEnv)
	if err != nil {
		t.Fatal(err)
	}
	if got.URL != "http://10.0.0.5:8443" {
		t.Errorf("URL %s, want http://10.0.0.5:8443", got.URL)
	}
	// STARPATH_BIND_ADDRESS overrides starpath.yaml, as it does for the bundle.
	if got, err := Local(cfg, func(k string) string { return map[string]string{"STARPATH_BIND_ADDRESS": "0.0.0.0"}[k] }); err != nil ||
		got.URL != "http://127.0.0.1:8443" {
		t.Errorf("all interfaces: %s, %v; want the loopback address", got.URL, err)
	}

	if err := os.Remove(filepath.Join(filepath.Dir(cfg), "secrets", "operator_token")); err != nil {
		t.Fatal(err)
	}
	if _, err := Local(cfg, noEnv); !errs.Is(err, gen.ErrConfigNotFound) {
		t.Errorf("without operator_token: %v", err)
	}
}

func toAny(t *testing.T, v any) any {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var out any
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestAMissingExplicitConfigIsAnError(t *testing.T) {
	userConfig := filepath.Join(t.TempDir(), "config.yaml")
	if err := (Profiles{Current: "staging", Profiles: map[string]ProfileEntry{"staging": {URL: "https://staging.example.com"}}}).Save(userConfig); err != nil {
		t.Fatal(err)
	}
	o := ResolveOptions{ConfigPath: filepath.Join(t.TempDir(), "starpth.yaml"), ConfigExplicit: true,
		UserConfig: userConfig, Store: fakeStore{"staging": stagingCred}, Getenv: noEnv}
	if _, err := Resolve(o); !errs.Is(err, gen.ErrConfigNotFound) {
		t.Errorf("a mistyped --config: %v, want CONFIG_NOT_FOUND rather than the current profile", err)
	}
}

func TestAnEmptyOperatorTokenIsNotReportedAsMissing(t *testing.T) {
	cfg := deployment(t)
	if err := os.WriteFile(filepath.Join(filepath.Dir(cfg), "secrets", "operator_token"), []byte("\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Local(cfg, noEnv); !errs.Is(err, gen.ErrConfigInvalid) {
		t.Errorf("an empty token: %v, want CONFIG_INVALID", err)
	}
}

func TestCleartext(t *testing.T) {
	for u, want := range map[string]bool{
		"http://starpath.example.com": true, "http://10.0.0.5:19480": true,
		"https://starpath.example.com": false, "http://127.0.0.1:19480": false,
		"http://localhost:19480": false, "http://[::1]:19480": false,
	} {
		if got := Cleartext(u); got != want {
			t.Errorf("Cleartext(%s) = %v, want %v", u, got, want)
		}
	}
}
