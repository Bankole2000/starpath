// Package config reads the gateway's settings from the environment, as the deployment
// bundle sets it (infra/compose/compose.yaml) and apps/gateway/.env.example documents it.
// Secrets (the database and Redis passwords, the bootstrap operator token) come from
// *_FILE paths, which are Compose secrets in a deployment.
package config

import (
	"errors"
	"net"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Bankole2000/starpath/packages/contracts/gen"
	"github.com/Bankole2000/starpath/packages/core/approvals"
	"github.com/Bankole2000/starpath/packages/core/authz"
	"github.com/Bankole2000/starpath/packages/core/errs"
	"github.com/Bankole2000/starpath/packages/core/secret"
)

// Settings are the gateway's settings.
type Settings struct {
	// ListenAddr is where the gateway listens (STARPATH_LISTEN_ADDR, default :19480).
	ListenAddr       string
	DatabaseURL      string
	DatabasePassword string
	RedisURL         string
	RedisPassword    string
	// OperatorToken is the bootstrap operator credential (STARPATH_OPERATOR_TOKEN_FILE).
	OperatorToken string
	// MCPURL is the mcp service's Streamable HTTP endpoint, which /mcp proxies to
	// (STARPATH_MCP_URL, e.g. http://mcp:19481/mcp). Without it /mcp answers 503.
	MCPURL string
	// DeploymentName is the deployment's name in /v1/health (STARPATH_DEPLOYMENT_NAME,
	// default starpath; the bundle passes starpath.yaml deployment.name).
	DeploymentName string
	// MinCLIVersion is the oldest CLI the gateway supports, in /v1/meta (CLI_MIN_VERSION,
	// default DefaultMinCLIVersion).
	MinCLIVersion string
	// ApprovalExpiryInterval is how often pending approval requests past their expiry are
	// marked expired (GATEWAY_APPROVAL_EXPIRY_INTERVAL, default 1m). Reads already report
	// them as expired; this keeps the stored status in step.
	ApprovalExpiryInterval time.Duration
	// CORSOrigins are the browser origins allowed to call the API (GATEWAY_CORS_ORIGINS,
	// comma-separated, default http://127.0.0.1:19483, the console).
	CORSOrigins []string
	LogLevel    string
	// Authz are the authorization settings (CREDENTIAL_DEFAULT_TTL_DAYS, RATE_LIMIT_*,
	// SEARCH_MAX_RESULTS, CREDENTIAL_VERIFY_CACHE_SIZE).
	Authz authz.Settings
	// Approvals are the approval settings (APPROVAL_TTL_HOURS, APPROVAL_REQUIRED_ACTIONS).
	Approvals approvals.Settings
	// MaxBodyBytes bounds a request body (GATEWAY_MAX_BODY_BYTES, default 1 MiB).
	MaxBodyBytes int64
	// ReadHeaderTimeout bounds how long a client may take to send its request headers
	// (GATEWAY_READ_HEADER_TIMEOUT, default 10s).
	ReadHeaderTimeout time.Duration
	// ShutdownTimeout is how long in-flight requests get to finish on SIGTERM
	// (GATEWAY_SHUTDOWN_TIMEOUT, default 10s).
	ShutdownTimeout time.Duration
}

// Defaults of the named settings (AGENTS.md, Configurable TBDs).
const (
	DefaultListenAddr        = ":19480"
	DefaultCORSOrigin        = "http://127.0.0.1:19483"
	DefaultReadHeaderTimeout = 10 * time.Second
	DefaultShutdownTimeout   = 10 * time.Second
	DefaultMaxBodyBytes      = 1 << 20
	DefaultDeploymentName    = "starpath"
	// DefaultMinCLIVersion is the first CLI with remote mode (M2).
	DefaultMinCLIVersion          = "0.2.0"
	DefaultApprovalExpiryInterval = time.Minute
)

var semver = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$`)

// Load reads the settings through getenv. Problems are CONFIG_INVALID, each one listed in
// details.problems; secret values never appear in them.
func Load(getenv func(string) string) (Settings, error) {
	s := Settings{
		ListenAddr:  orDefault(getenv("STARPATH_LISTEN_ADDR"), DefaultListenAddr),
		DatabaseURL: getenv("STARPATH_DATABASE_URL"),
		RedisURL:    getenv("STARPATH_REDIS_URL"),
		MCPURL:      getenv("STARPATH_MCP_URL"),
		LogLevel:    orDefault(getenv("STARPATH_LOG_LEVEL"), "info"),

		DeploymentName: orDefault(getenv("STARPATH_DEPLOYMENT_NAME"), DefaultDeploymentName),
		MinCLIVersion:  orDefault(getenv("CLI_MIN_VERSION"), DefaultMinCLIVersion),
	}
	var problems []map[string]string
	add := func(variable, message string) {
		problems = append(problems, map[string]string{"variable": variable, "message": message})
	}
	if _, port, err := net.SplitHostPort(s.ListenAddr); err != nil || port == "" {
		add("STARPATH_LISTEN_ADDR", "must be host:port or :port")
	}
	if s.DatabaseURL == "" {
		add("STARPATH_DATABASE_URL", "is required")
	}
	if s.RedisURL == "" {
		add("STARPATH_REDIS_URL", "is required")
	}
	if s.MCPURL != "" {
		if u, err := url.Parse(s.MCPURL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
			add("STARPATH_MCP_URL", "must be an http or https URL such as http://mcp:19481/mcp")
		}
	}
	if !semver.MatchString(s.MinCLIVersion) {
		add("CLI_MIN_VERSION", "must be a semantic version such as 0.2.0")
	}
	origins, err := corsOrigins(orDefault(getenv("GATEWAY_CORS_ORIGINS"), DefaultCORSOrigin))
	if err != nil {
		add("GATEWAY_CORS_ORIGINS", err.Error())
	}
	s.CORSOrigins = origins
	if s.ReadHeaderTimeout, err = duration(getenv, "GATEWAY_READ_HEADER_TIMEOUT", DefaultReadHeaderTimeout); err != nil {
		add("GATEWAY_READ_HEADER_TIMEOUT", err.Error())
	}
	if s.ShutdownTimeout, err = duration(getenv, "GATEWAY_SHUTDOWN_TIMEOUT", DefaultShutdownTimeout); err != nil {
		add("GATEWAY_SHUTDOWN_TIMEOUT", err.Error())
	}
	if s.ApprovalExpiryInterval, err = duration(getenv, "GATEWAY_APPROVAL_EXPIRY_INTERVAL", DefaultApprovalExpiryInterval); err != nil {
		add("GATEWAY_APPROVAL_EXPIRY_INTERVAL", err.Error())
	}
	s.MaxBodyBytes = DefaultMaxBodyBytes
	if v := strings.TrimSpace(getenv("GATEWAY_MAX_BODY_BYTES")); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 1024 {
			add("GATEWAY_MAX_BODY_BYTES", "must be a whole number of at least 1024")
		} else {
			s.MaxBodyBytes = n
		}
	}
	s.Authz, err = authz.LoadSettings(getenv)
	addProblems(err, add)
	s.Approvals, err = approvals.LoadSettings(getenv)
	addProblems(err, add)
	for _, f := range []struct {
		variable string
		into     *string
		required bool
	}{
		{"STARPATH_DATABASE_PASSWORD_FILE", &s.DatabasePassword, false},
		{"STARPATH_REDIS_PASSWORD_FILE", &s.RedisPassword, false},
		{"STARPATH_OPERATOR_TOKEN_FILE", &s.OperatorToken, true},
	} {
		path := getenv(f.variable)
		if path == "" {
			if f.required {
				add(f.variable, "is required")
			}
			continue
		}
		// secret.ReadFile strips the line ending a secret file may have.
		v, err := secret.ReadFile(path)
		if err != nil {
			add(f.variable, "the secret file can't be read or is empty")
			continue
		}
		*f.into = v
	}
	if len(problems) > 0 {
		return s, errs.New(gen.ErrConfigInvalid,
			errs.WithMessage("The gateway's environment is not valid."),
			errs.WithHint("Check the gateway service's environment and secrets in compose.yaml."),
			errs.WithDetail("problems", problems))
	}
	return s, nil
}

// addProblems adds the problems a core LoadSettings reported.
func addProblems(err error, add func(variable, message string)) {
	var e *errs.Error
	if errors.As(err, &e) {
		if list, ok := e.Details["problems"].([]map[string]string); ok {
			for _, p := range list {
				add(p["path"], p["message"])
			}
		}
	}
}

// Secrets are the secret values of s, for the log redactor.
func (s Settings) Secrets() []string {
	return []string{s.DatabasePassword, s.RedisPassword, s.OperatorToken}
}

// corsOrigins parses a comma-separated list of origins: scheme://host[:port], no path.
func corsOrigins(raw string) ([]string, error) {
	var out []string
	for _, o := range strings.Split(raw, ",") {
		o = strings.TrimSpace(o)
		if o == "" {
			continue
		}
		u, err := url.Parse(o)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" ||
			(u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.User != nil {
			return nil, errors.New("must be origins such as http://127.0.0.1:19483, separated by commas")
		}
		out = append(out, u.Scheme+"://"+u.Host)
	}
	return out, nil
}

func orDefault(v, def string) string {
	if v == "" {
		return def
	}
	return v
}

func duration(getenv func(string) string, name string, def time.Duration) (time.Duration, error) {
	v := getenv(name)
	if v == "" {
		return def, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil || d <= 0 {
		return 0, errInvalidDuration
	}
	return d, nil
}

var errInvalidDuration = errors.New("must be a positive duration such as 10s or 1m")

// Port returns the port of addr (host:port or :port).
func Port(addr string) string {
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		return strconv.Itoa(19480)
	}
	return port
}
