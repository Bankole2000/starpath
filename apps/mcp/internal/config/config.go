// Package config reads the mcp service's settings from the environment, as the deployment
// bundle sets it (infra/compose/compose.yaml) and apps/mcp/.env.example documents it. The
// service holds no credential: every gateway call uses the caller's own.
package config

import (
	"errors"
	"net"
	"net/url"
	"time"

	"github.com/Bankole2000/starpath/packages/contracts/gen"
	"github.com/Bankole2000/starpath/packages/core/errs"
)

// Settings are the mcp service's settings.
type Settings struct {
	// ListenAddr is where the service listens (STARPATH_LISTEN_ADDR, default :19481).
	ListenAddr string
	// GatewayURL is the gateway every call goes to (STARPATH_GATEWAY_URL, required).
	GatewayURL string
	LogLevel   string
	// GatewayTimeout bounds one call to the gateway (MCP_GATEWAY_TIMEOUT, default 30s).
	GatewayTimeout time.Duration
	// ReadHeaderTimeout bounds how long a client may take to send its request headers
	// (MCP_READ_HEADER_TIMEOUT, default 10s).
	ReadHeaderTimeout time.Duration
	// ShutdownTimeout is how long in-flight requests get to finish on SIGTERM
	// (MCP_SHUTDOWN_TIMEOUT, default 10s).
	ShutdownTimeout time.Duration
}

// Defaults of the named settings (AGENTS.md, Configurable TBDs).
const (
	DefaultListenAddr        = ":19481"
	DefaultGatewayTimeout    = 30 * time.Second
	DefaultReadHeaderTimeout = 10 * time.Second
	DefaultShutdownTimeout   = 10 * time.Second
)

// Load reads the settings through getenv. Problems are CONFIG_INVALID, each one listed in
// details.problems.
func Load(getenv func(string) string) (Settings, error) {
	s := Settings{
		ListenAddr: orDefault(getenv("STARPATH_LISTEN_ADDR"), DefaultListenAddr),
		GatewayURL: getenv("STARPATH_GATEWAY_URL"),
		LogLevel:   orDefault(getenv("STARPATH_LOG_LEVEL"), "info"),
	}
	var problems []map[string]string
	add := func(variable, message string) {
		problems = append(problems, map[string]string{"variable": variable, "message": message})
	}
	if _, port, err := net.SplitHostPort(s.ListenAddr); err != nil || port == "" {
		add("STARPATH_LISTEN_ADDR", "must be host:port or :port")
	}
	if s.GatewayURL == "" {
		add("STARPATH_GATEWAY_URL", "is required")
	} else if u, err := url.Parse(s.GatewayURL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		add("STARPATH_GATEWAY_URL", "must be an http or https URL such as http://gateway:19480")
	}
	var err error
	if s.GatewayTimeout, err = duration(getenv, "MCP_GATEWAY_TIMEOUT", DefaultGatewayTimeout); err != nil {
		add("MCP_GATEWAY_TIMEOUT", err.Error())
	}
	if s.ReadHeaderTimeout, err = duration(getenv, "MCP_READ_HEADER_TIMEOUT", DefaultReadHeaderTimeout); err != nil {
		add("MCP_READ_HEADER_TIMEOUT", err.Error())
	}
	if s.ShutdownTimeout, err = duration(getenv, "MCP_SHUTDOWN_TIMEOUT", DefaultShutdownTimeout); err != nil {
		add("MCP_SHUTDOWN_TIMEOUT", err.Error())
	}
	if len(problems) > 0 {
		return s, errs.New(gen.ErrConfigInvalid,
			errs.WithMessage("The mcp service's environment is not valid."),
			errs.WithHint("Check the mcp service's environment in compose.yaml."),
			errs.WithDetail("problems", problems))
	}
	return s, nil
}

// Port returns the port of addr (host:port or :port).
func Port(addr string) string {
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		return ""
	}
	return port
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
