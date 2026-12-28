package deploy

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"

	"github.com/Bankole2000/starpath/packages/contracts/gen"
	"github.com/Bankole2000/starpath/packages/core/config"
	"github.com/Bankole2000/starpath/packages/core/errs"
)

// Defaults compose.yaml uses for settings starpath.yaml may leave out (infra/compose
// .env.example).
const (
	DefaultGatewayPort = 19480
	DefaultCORSOrigin  = "http://127.0.0.1:19483"
)

// EnvExampleFile is the bundle's template of every .env variable, with what each one is.
const EnvExampleFile = ".env.example"

const envHeader = "# Written by starpath from starpath.yaml. `starpath up` rewrites the variables that come from\n" +
	"# starpath.yaml, so change those there; other lines (settings such as RATE_LIMIT_DEFAULT_RPS)\n" +
	"# are kept. " + EnvExampleFile + " beside this file lists every variable.\n"

// EnvVar is one variable of the deployment's .env.
type EnvVar struct {
	Name, Value string
}

// ConfigVars are the .env variables that come from starpath.yaml (cfg as config.Load returns
// it, with defaults and STARPATH_* overrides applied), in .env.example's order. dir is the
// deployment folder, against which deployment.dataDir is resolved.
func ConfigVars(dir string, cfg gen.Config) []EnvVar {
	logLevel := string(config.DefaultLogLevel)
	if cfg.Logging != nil && cfg.Logging.Level != "" {
		logLevel = string(cfg.Logging.Level)
	}
	bind := config.DefaultBindAddress
	if cfg.Network != nil && cfg.Network.BindAddress != "" {
		bind = cfg.Network.BindAddress
	}
	port, origins := DefaultGatewayPort, []string{DefaultCORSOrigin}
	var gatewayImage, mcpImage string
	if g := cfg.Gateway; g != nil {
		if g.Port != 0 {
			port = g.Port
		}
		if len(g.CorsOrigins) > 0 {
			origins = g.CorsOrigins
		}
		if g.Image != nil {
			gatewayImage = *g.Image
		}
	}
	if cfg.Mcp != nil && cfg.Mcp.Image != nil {
		mcpImage = *cfg.Mcp.Image
	}
	vars := []EnvVar{
		{"COMPOSE_PROJECT_NAME", cfg.Deployment.Name},
		{"STARPATH_DATA_DIR", ResolveDataDir(dir, cfg.Deployment.DataDir)},
		{"STARPATH_LOG_LEVEL", logLevel},
		{"STARPATH_BIND_ADDRESS", bind},
		{"STARPATH_GATEWAY_PORT", strconv.Itoa(port)},
		{"GATEWAY_CORS_ORIGINS", strings.Join(origins, ",")},
		// Empty means compose.yaml's default: the image of STARPATH_VERSION.
		{"STARPATH_GATEWAY_IMAGE", gatewayImage},
		{"STARPATH_MCP_IMAGE", mcpImage},
	}
	uid, gid := hostIDs()
	return append(vars, EnvVar{"STARPATH_UID", uid}, EnvVar{"STARPATH_GID", gid})
}

// hostIDs are the current user's user and group IDs, which the gateway runs as so that it
// can read the secrets/ files (mode 0600, owned by that user), as the pipeline's jobs do.
// They are empty on Windows, where Compose then uses the image's own user.
func hostIDs() (uid, gid string) {
	if runtime.GOOS == "windows" || os.Getuid() < 0 || os.Getgid() < 0 {
		return "", ""
	}
	return strconv.Itoa(os.Getuid()), strconv.Itoa(os.Getgid())
}

var envKey = regexp.MustCompile(`^\s*(?:export\s+)?([A-Za-z_][A-Za-z0-9_]*)\s*=`)

// MergeEnv is existing (a .env, or nil) with every variable of set written, replacing its
// earlier value, and each of ifMissing added only when existing lacks it. Every other line
// is kept as it was. Empty values are written as empty, which Compose treats as unset for
// the ${VAR:-default} references in compose.yaml.
func MergeEnv(existing []byte, set, ifMissing []EnvVar) []byte {
	want := map[string]string{}
	for _, v := range set {
		want[v.Name] = v.Value
	}
	present := map[string]bool{}
	var out bytes.Buffer
	if len(bytes.TrimSpace(existing)) == 0 {
		out.WriteString(envHeader)
	}
	for _, line := range strings.SplitAfter(string(existing), "\n") {
		if line == "" {
			continue
		}
		m := envKey.FindStringSubmatch(line)
		if m == nil {
			out.WriteString(line)
			continue
		}
		name := m[1]
		value, owned := want[name]
		switch {
		case owned && present[name]:
			// a repeated variable: the first one now holds the value
		case owned:
			out.WriteString(envLine(name, value))
		default:
			out.WriteString(line)
			if !strings.HasSuffix(line, "\n") {
				out.WriteString("\n")
			}
		}
		present[name] = true
	}
	for _, v := range set {
		if !present[v.Name] {
			out.WriteString(envLine(v.Name, v.Value))
			present[v.Name] = true
		}
	}
	for _, v := range ifMissing {
		if !present[v.Name] {
			out.WriteString(envLine(v.Name, v.Value))
		}
	}
	return out.Bytes()
}

// plainValue is a value Compose reads the same with or without quotes.
var plainValue = regexp.MustCompile(`^[A-Za-z0-9_.:/@,+-]*$`)

// envLine writes simple values as they are and quotes the others in single quotes, which
// Compose takes literally (Windows paths keep their backslashes); checkEnvValues refuses
// values with a single quote or a line break.
func envLine(name, value string) string {
	// The data folder is a path, quoted on every OS as init has always written it.
	if plainValue.MatchString(value) && name != "STARPATH_DATA_DIR" {
		return name + "=" + value + "\n"
	}
	return name + "='" + value + "'\n"
}

// SyncEnv rewrites the deployment's .env so the variables that come from starpath.yaml match
// cfg (ConfigVars), keeping every other line, and adds STARPATH_VERSION=version when it is
// missing: an existing version is kept, since changing it is an upgrade. It reports whether
// the file changed.
func SyncEnv(dir string, cfg gen.Config, version string) (bool, error) {
	path := filepath.Join(dir, EnvFile)
	existing, err := os.ReadFile(path) //nolint:gosec // the deployment folder's own file
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return false, errs.Wrap(gen.ErrInternal, err,
			errs.WithMessage("Could not read %s.", EnvFile), errs.WithDetail("path", path))
	}
	vars := ConfigVars(dir, cfg)
	if err := checkEnvValues(vars); err != nil {
		return false, err
	}
	next := MergeEnv(existing, vars, []EnvVar{{"STARPATH_VERSION", orDev(version)}})
	if bytes.Equal(next, existing) {
		return false, nil
	}
	if err := writeFile(path, next, 0o644); err != nil {
		return false, errs.Wrap(gen.ErrInternal, err,
			errs.WithMessage("Could not write %s.", EnvFile),
			errs.WithHint("Check that the deployment folder is writable."), errs.WithDetail("path", path))
	}
	return true, nil
}

// checkEnvValues refuses values .env can't hold.
func checkEnvValues(vars []EnvVar) error {
	for _, v := range vars {
		if strings.ContainsAny(v.Value, "'\r\n") {
			return errs.New(gen.ErrConfigInvalid,
				errs.WithMessage("%s can't contain a single quote or a line break (%q).", v.Name, v.Value),
				errs.WithHint("Change the matching setting in starpath.yaml."),
				errs.WithDetail("variable", v.Name))
		}
	}
	return nil
}

func orDev(version string) string {
	if version == "" {
		return "dev"
	}
	return version
}
