// Package config loads a deployment's starpath.yaml (schema: packages/contracts
// config.v1.json) with STARPATH_* environment overrides, validates it, reports every
// problem with its path and source, and fills in the defaults.
package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"

	"github.com/goccy/go-yaml"

	"github.com/Bankole2000/starpath/packages/contracts"
	"github.com/Bankole2000/starpath/packages/contracts/gen"
	"github.com/Bankole2000/starpath/packages/core/errs"
)

// FileName is the configuration file's name in a deployment folder.
const FileName = "starpath.yaml"

// Defaults, as in config.v1.json.
const (
	DefaultDataDir      = "./data"
	DefaultBindAddress  = "127.0.0.1"
	DefaultPostgresPort = 5432
	DefaultRedisPort    = 6379
	DefaultLicence      = "ODbL-1.0"
	DefaultLogLevel     = gen.ConfigLoggingLevelInfo
)

// Override maps an environment variable to the setting it replaces.
type Override struct {
	Env  string
	Path []string // JSON path of the setting, e.g. ["logging", "level"]
	Int  bool     // the setting is an integer
}

// Overrides lists every environment variable that can replace a setting.
var Overrides = []Override{
	{Env: "STARPATH_DEPLOYMENT_NAME", Path: []string{"deployment", "name"}},
	{Env: "STARPATH_DATA_DIR", Path: []string{"deployment", "dataDir"}},
	{Env: "STARPATH_BIND_ADDRESS", Path: []string{"network", "bindAddress"}},
	{Env: "STARPATH_POSTGRES_IMAGE", Path: []string{"postgres", "image"}},
	{Env: "STARPATH_POSTGRES_PORT", Path: []string{"postgres", "port"}, Int: true},
	{Env: "STARPATH_REDIS_IMAGE", Path: []string{"redis", "image"}},
	{Env: "STARPATH_REDIS_PORT", Path: []string{"redis", "port"}, Int: true},
	{Env: "STARPATH_DATASET_REGION", Path: []string{"dataset", "region"}},
	{Env: "STARPATH_DATASET_SOURCE_URL", Path: []string{"dataset", "sourceUrl"}},
	{Env: "STARPATH_DATASET_CHECKSUM_URL", Path: []string{"dataset", "checksumUrl"}},
	{Env: "STARPATH_DATASET_LICENCE", Path: []string{"dataset", "licence"}},
	{Env: "STARPATH_LOG_LEVEL", Path: []string{"logging", "level"}},
}

// Problem is one invalid or missing setting.
type Problem struct {
	// Path is the setting's JSON Pointer, e.g. "/deployment/name" ("" for the whole file).
	Path string `json:"path"`
	// Source is where the value came from: the file, or the environment variable.
	Source  string `json:"source"`
	Message string `json:"message"`
}

// Loaded is a valid configuration with its defaults filled in.
type Loaded struct {
	Config gen.Config
	// Path is the absolute path of the file it was read from ("" when read from bytes).
	Path string
}

// Getenv looks up environment variables; tests replace it.
type Getenv func(string) string

// Load reads, overrides, validates and completes the configuration in path.
// Errors are *errs.Error: CONFIG_NOT_FOUND, or CONFIG_INVALID with details.problems.
func Load(path string, getenv Getenv) (*Loaded, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, errs.Wrap(gen.ErrConfigInvalid, err)
	}
	data, err := os.ReadFile(abs) //nolint:gosec // the configuration path is the user's choice
	if errors.Is(err, fs.ErrNotExist) {
		return nil, errs.New(gen.ErrConfigNotFound, errs.WithDetail("path", abs))
	}
	if err != nil {
		return nil, errs.Wrap(gen.ErrConfigInvalid, err, errs.WithDetail("path", abs))
	}
	l, err := Parse(data, abs, getenv)
	if err != nil {
		return nil, err
	}
	l.Path = abs
	return l, nil
}

// Parse is Load for configuration text; source names it in problems.
func Parse(data []byte, source string, getenv Getenv) (*Loaded, error) {
	if getenv == nil {
		getenv = os.Getenv
	}
	doc, problem := decodeYAML(data, source)
	if problem != nil {
		return nil, invalid([]Problem{*problem})
	}
	fromEnv := applyOverrides(doc, getenv)

	if err := contracts.Validate(contracts.SchemaConfig, doc); err != nil {
		var verr *contracts.ValidationError
		if !errors.As(err, &verr) {
			return nil, errs.Wrap(gen.ErrInternal, err)
		}
		problems := make([]Problem, 0, len(verr.Problems))
		for _, p := range verr.Problems {
			src := source
			if env, ok := fromEnv[p.Path]; ok {
				src = env
			}
			problems = append(problems, Problem{Path: p.Path, Source: src, Message: p.Message})
		}
		return nil, invalid(problems)
	}

	raw, err := json.Marshal(doc)
	if err != nil {
		return nil, errs.Wrap(gen.ErrInternal, err)
	}
	var cfg gen.Config
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&cfg); err != nil {
		return nil, errs.Wrap(gen.ErrInternal, err)
	}
	applyDefaults(&cfg)
	return &Loaded{Config: cfg}, nil
}

// decodeYAML turns YAML into the JSON-shaped values the schema validator expects.
func decodeYAML(data []byte, source string) (map[string]any, *Problem) {
	if len(bytes.TrimSpace(data)) == 0 {
		return map[string]any{}, nil
	}
	js, err := yaml.YAMLToJSON(data)
	if err != nil {
		return nil, &Problem{Path: "", Source: source, Message: "not valid YAML: " + yaml.FormatError(err, false, true)}
	}
	var doc any
	dec := json.NewDecoder(bytes.NewReader(js))
	dec.UseNumber()
	if err := dec.Decode(&doc); err != nil {
		return nil, &Problem{Path: "", Source: source, Message: "not valid YAML: " + err.Error()}
	}
	m, ok := doc.(map[string]any)
	if !ok {
		return nil, &Problem{Path: "", Source: source, Message: "must be a mapping of settings"}
	}
	return m, nil
}

// applyOverrides sets each overridden value in doc and returns pointer → variable name.
func applyOverrides(doc map[string]any, getenv Getenv) map[string]string {
	from := map[string]string{}
	for _, o := range Overrides {
		v := getenv(o.Env)
		if v == "" {
			continue
		}
		var value any = v
		if o.Int {
			if n, err := strconv.Atoi(v); err == nil {
				value = json.Number(strconv.Itoa(n))
			} // otherwise keep the string: the schema reports it as not an integer
		}
		m := doc
		for _, key := range o.Path[:len(o.Path)-1] {
			child, ok := m[key].(map[string]any)
			if !ok {
				child = map[string]any{}
				m[key] = child
			}
			m = child
		}
		m[o.Path[len(o.Path)-1]] = value
		from["/"+joinPath(o.Path)] = o.Env
	}
	return from
}

func joinPath(p []string) string {
	s := p[0]
	for _, part := range p[1:] {
		s += "/" + part
	}
	return s
}

func applyDefaults(c *gen.Config) {
	if c.Deployment.DataDir == "" {
		c.Deployment.DataDir = DefaultDataDir
	}
	if c.Network == nil {
		c.Network = &gen.ConfigNetwork{}
	}
	if c.Network.BindAddress == "" {
		c.Network.BindAddress = DefaultBindAddress
	}
	if c.Postgres == nil {
		c.Postgres = &gen.ConfigPostgres{}
	}
	if c.Postgres.Port == 0 {
		c.Postgres.Port = DefaultPostgresPort
	}
	if c.Redis == nil {
		c.Redis = &gen.ConfigRedis{}
	}
	if c.Redis.Port == 0 {
		c.Redis.Port = DefaultRedisPort
	}
	if c.Dataset == nil {
		c.Dataset = &gen.ConfigDataset{}
	}
	if c.Dataset.Licence == "" {
		c.Dataset.Licence = DefaultLicence
	}
	if c.Logging == nil {
		c.Logging = &gen.ConfigLogging{}
	}
	if c.Logging.Level == "" {
		c.Logging.Level = DefaultLogLevel
	}
}

func invalid(problems []Problem) error {
	sort.SliceStable(problems, func(i, j int) bool { return problems[i].Path < problems[j].Path })
	msg := fmt.Sprintf("The configuration has %d problem(s).", len(problems))
	if len(problems) == 1 {
		msg = "The configuration has 1 problem."
	}
	return errs.New(gen.ErrConfigInvalid, errs.WithMessage("%s", msg), errs.WithDetail("problems", problems))
}

// DataDir is the absolute data folder: deployment.dataDir, relative to the configuration
// file's folder when it is relative.
func (l *Loaded) DataDir() string {
	d := l.Config.Deployment.DataDir
	if filepath.IsAbs(d) || l.Path == "" {
		return filepath.Clean(d)
	}
	return filepath.Join(filepath.Dir(l.Path), d)
}

// Problems returns the problems listed in a CONFIG_INVALID error, or nil.
func Problems(err error) []Problem {
	var e *errs.Error
	if !errors.As(err, &e) || e.Code != gen.ErrConfigInvalid {
		return nil
	}
	p, _ := e.Details["problems"].([]Problem)
	return p
}
