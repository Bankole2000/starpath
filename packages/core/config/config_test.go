package config_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Bankole2000/starpath/packages/contracts/gen"
	"github.com/Bankole2000/starpath/packages/core/config"
	"github.com/Bankole2000/starpath/packages/core/errs"
)

func env(vars map[string]string) config.Getenv {
	return func(k string) string { return vars[k] }
}

func TestMinimalConfigGetsDefaults(t *testing.T) {
	l, err := config.Parse([]byte("deployment:\n  name: starpath\n"), "starpath.yaml", env(nil))
	if err != nil {
		t.Fatal(err)
	}
	c := l.Config
	if c.Deployment.DataDir != "./data" || c.Network.BindAddress != "127.0.0.1" ||
		c.Postgres.Port != 5432 || c.Redis.Port != 6379 || c.Dataset.Licence != "ODbL-1.0" ||
		c.Logging.Level != gen.ConfigLoggingLevelInfo {
		t.Fatalf("defaults not applied: %+v %+v %+v %+v %+v %+v", c.Deployment, *c.Network, *c.Postgres, *c.Redis, *c.Dataset, *c.Logging)
	}
}

func TestEveryProblemIsReportedWithItsPath(t *testing.T) {
	yaml := `
deployment:
  name: Not_Valid
  datadir: ./typo
postgres:
  port: 70000
logging:
  level: loud
`
	_, err := config.Parse([]byte(yaml), "starpath.yaml", env(nil))
	if !errs.Is(err, gen.ErrConfigInvalid) {
		t.Fatalf("want CONFIG_INVALID, got %v", err)
	}
	if code := errs.ExitCode(err); code != 2 {
		t.Errorf("exit code %d, want 2", code)
	}
	got := map[string]bool{}
	for _, p := range config.Problems(err) {
		if p.Message == "" || p.Source != "starpath.yaml" {
			t.Errorf("problem %+v needs a message and the file as source", p)
		}
		got[p.Path] = true
	}
	for _, want := range []string{"/deployment", "/deployment/name", "/logging/level", "/postgres/port"} {
		if !got[want] {
			t.Errorf("no problem at %s; got %v", want, got)
		}
	}
}

func TestMissingRequiredSetting(t *testing.T) {
	_, err := config.Parse([]byte("logging:\n  level: info\n"), "starpath.yaml", env(nil))
	ps := config.Problems(err)
	if len(ps) != 1 || ps[0].Path != "" {
		t.Fatalf("want one problem at the root (missing deployment), got %+v", ps)
	}
}

func TestEnvironmentOverrides(t *testing.T) {
	l, err := config.Parse([]byte("deployment:\n  name: starpath\nlogging:\n  level: info\n"), "starpath.yaml",
		env(map[string]string{"STARPATH_LOG_LEVEL": "debug", "STARPATH_POSTGRES_PORT": "6543", "STARPATH_DATA_DIR": "/srv/data"}))
	if err != nil {
		t.Fatal(err)
	}
	if l.Config.Logging.Level != gen.ConfigLoggingLevelDebug || l.Config.Postgres.Port != 6543 || l.Config.Deployment.DataDir != "/srv/data" {
		t.Fatalf("overrides not applied: %+v", l.Config)
	}
}

func TestInvalidOverrideNamesTheVariable(t *testing.T) {
	_, err := config.Parse([]byte("deployment:\n  name: starpath\n"), "starpath.yaml",
		env(map[string]string{"STARPATH_REDIS_PORT": "six", "STARPATH_LOG_LEVEL": "chatty"}))
	sources := map[string]string{}
	for _, p := range config.Problems(err) {
		sources[p.Path] = p.Source
	}
	if sources["/redis/port"] != "STARPATH_REDIS_PORT" || sources["/logging/level"] != "STARPATH_LOG_LEVEL" {
		t.Fatalf("want problems sourced from the variables, got %v (%v)", sources, err)
	}
}

func TestMalformedYAML(t *testing.T) {
	for name, text := range map[string]string{
		"syntax":    "deployment: [unclosed\n",
		"not a map": "- a\n- b\n",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := config.Parse([]byte(text), "starpath.yaml", env(nil))
			ps := config.Problems(err)
			if len(ps) != 1 || ps[0].Path != "" || ps[0].Message == "" {
				t.Fatalf("want one problem for the whole file, got %+v (%v)", ps, err)
			}
		})
	}
}

func TestLoadMissingFileAndDataDir(t *testing.T) {
	dir := t.TempDir()
	_, err := config.Load(filepath.Join(dir, config.FileName), env(nil))
	if !errs.Is(err, gen.ErrConfigNotFound) || errs.ExitCode(err) != 2 {
		t.Fatalf("want CONFIG_NOT_FOUND (exit 2), got %v", err)
	}

	path := filepath.Join(dir, config.FileName)
	if err := os.WriteFile(path, []byte("deployment:\n  name: starpath\n  dataDir: ./data\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	l, err := config.Load(path, env(nil))
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(dir, "data"); l.DataDir() != want {
		t.Fatalf("DataDir = %s, want %s", l.DataDir(), want)
	}
}
