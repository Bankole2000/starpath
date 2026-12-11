package app

import (
	"errors"
	"strconv"
	"time"

	"github.com/Bankole2000/starpath/packages/contracts/gen"
	"github.com/Bankole2000/starpath/packages/core/errs"
	"github.com/Bankole2000/starpath/packages/core/secret"
)

// Settings come from the environment, as the deployment bundle sets it
// (infra/compose/compose.yaml) and apps/pipeline/.env.example documents it.
type Settings struct {
	DatabaseURL      string
	DatabasePassword string
	RedisURL         string
	RedisPassword    string
	DataDir          string
	LogLevel         string
	HealthTimeout    time.Duration // per check
	MigrateTimeout   time.Duration

	// Dataset defaults (starpath.yaml dataset.*); `data import` flags override them.
	DatasetRegion      string
	DatasetSourceURL   string
	DatasetChecksumURL string
	DatasetLicence     string
	DownloadTimeout    time.Duration
	DownloadRetries    int
	ValidateTimeout    time.Duration
}

// Defaults of the named settings (AGENTS.md, Configurable TBDs).
const (
	DefaultDataDir        = "./data"
	DefaultHealthTimeout  = 2 * time.Second
	DefaultMigrateTimeout = 5 * time.Minute
	// DATASET_DOWNLOAD_TIMEOUT (docs/TECHNICAL.md, External integrations).
	DefaultDownloadTimeout = 2 * time.Hour
	DefaultDownloadRetries = 3
	// Reading a large country extract takes minutes; a whole planet file longer.
	DefaultValidateTimeout = 1 * time.Hour
)

// LoadSettings reads the settings. Passwords come from *_PASSWORD_FILE (Compose secrets);
// unset files mean no password (local trust authentication). Problems are CONFIG_INVALID,
// with each one listed in details.problems.
func LoadSettings(getenv func(string) string) (Settings, error) {
	s := Settings{
		DatabaseURL: getenv("STARPATH_DATABASE_URL"),
		RedisURL:    getenv("STARPATH_REDIS_URL"),
		DataDir:     orDefault(getenv("STARPATH_DATA_DIR"), DefaultDataDir),
		LogLevel:    orDefault(getenv("STARPATH_LOG_LEVEL"), "info"),

		DatasetRegion:      getenv("STARPATH_DATASET_REGION"),
		DatasetSourceURL:   getenv("STARPATH_DATASET_SOURCE_URL"),
		DatasetChecksumURL: getenv("STARPATH_DATASET_CHECKSUM_URL"),
		DatasetLicence:     getenv("STARPATH_DATASET_LICENCE"),
	}
	var problems []map[string]string
	add := func(variable, message string) {
		problems = append(problems, map[string]string{"variable": variable, "message": message})
	}
	if s.DatabaseURL == "" {
		add("STARPATH_DATABASE_URL", "is required")
	}
	if s.RedisURL == "" {
		add("STARPATH_REDIS_URL", "is required")
	}
	var err error
	if s.HealthTimeout, err = duration(getenv, "STARPATH_HEALTH_TIMEOUT", DefaultHealthTimeout); err != nil {
		add("STARPATH_HEALTH_TIMEOUT", err.Error())
	}
	if s.MigrateTimeout, err = duration(getenv, "STARPATH_MIGRATE_TIMEOUT", DefaultMigrateTimeout); err != nil {
		add("STARPATH_MIGRATE_TIMEOUT", err.Error())
	}
	if s.DownloadTimeout, err = duration(getenv, "STARPATH_DATASET_DOWNLOAD_TIMEOUT", DefaultDownloadTimeout); err != nil {
		add("STARPATH_DATASET_DOWNLOAD_TIMEOUT", err.Error())
	}
	if s.ValidateTimeout, err = duration(getenv, "STARPATH_DATASET_VALIDATE_TIMEOUT", DefaultValidateTimeout); err != nil {
		add("STARPATH_DATASET_VALIDATE_TIMEOUT", err.Error())
	}
	s.DownloadRetries = DefaultDownloadRetries
	if v := getenv("STARPATH_DATASET_DOWNLOAD_RETRIES"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			add("STARPATH_DATASET_DOWNLOAD_RETRIES", "must be a whole number, 0 or more")
		} else {
			s.DownloadRetries = n
		}
	}
	for _, p := range []struct {
		variable string
		into     *string
	}{
		{"STARPATH_DATABASE_PASSWORD_FILE", &s.DatabasePassword},
		{"STARPATH_REDIS_PASSWORD_FILE", &s.RedisPassword},
	} {
		path := getenv(p.variable)
		if path == "" {
			continue
		}
		// secret.ReadFile strips the line ending a secret file may have.
		v, err := secret.ReadFile(path)
		if err != nil {
			add(p.variable, "the secret file can't be read or is empty")
			continue
		}
		*p.into = v
	}
	if len(problems) > 0 {
		return s, errs.New(gen.ErrConfigInvalid,
			errs.WithMessage("The pipeline's environment is not valid."),
			errs.WithHint("Check the pipeline service's environment and secrets in compose.yaml."),
			errs.WithDetail("problems", problems))
	}
	return s, nil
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

var errInvalidDuration = errors.New("must be a positive duration such as 30s or 5m")
