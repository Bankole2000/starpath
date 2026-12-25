// Package deploy creates and reads deployment folders: starpath.yaml, the Compose bundle,
// the generated .env and secrets/ (docs/DESIGN.md, FLOW-001; infra/compose).
package deploy

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/Bankole2000/starpath/apps/cli/internal/bundle"
	"github.com/Bankole2000/starpath/packages/contracts/gen"
	"github.com/Bankole2000/starpath/packages/core/config"
	"github.com/Bankole2000/starpath/packages/core/errs"
)

// File names in a deployment folder.
const (
	ConfigFile  = config.FileName // starpath.yaml
	ComposeFile = "compose.yaml"
	EnvFile     = ".env"
	SecretsDir  = "secrets"
)

// Secrets the bundle mounts (compose.yaml, secrets). Each is a file holding the value only,
// with no line ending.
var Secrets = []string{"postgres_password", "redis_password", OperatorTokenSecret}

// OperatorTokenSecret is the bootstrap operator credential (sp_op_…), which the gateway makes
// its one operator credential at start and the CLI's local profile uses (M2 wave contract).
const OperatorTokenSecret = "operator_token"

// DefaultName is the deployment name when init isn't given one.
const DefaultName = "starpath"

var namePattern = regexp.MustCompile(`^[a-z][a-z0-9-]{0,62}$`)

// InitOptions are init's inputs.
type InitOptions struct {
	Dir     string // deployment folder; created if missing
	Name    string // deployment.name
	Version string // the CLI version: the images' tag in .env (STARPATH_VERSION)
	Force   bool   // overwrite starpath.yaml, compose.yaml, images/ and .env; secrets are kept
	DryRun  bool   // report what would happen, write nothing
}

type plannedFile struct {
	rel    string // slash-separated, relative to the folder
	data   []byte
	mode   fs.FileMode
	secret bool // generated once and never replaced
}

// Init writes a deployment folder. Without Force it refuses (DEPLOYMENT_EXISTS) when the
// folder already holds starpath.yaml or compose.yaml. Existing secrets are always kept: a
// new password would lock the deployment out of its existing database.
func Init(o InitOptions) (gen.InitResult, error) {
	if o.Name == "" {
		o.Name = DefaultName
	}
	if !namePattern.MatchString(o.Name) {
		return gen.InitResult{}, errs.New(gen.ErrUsageInvalid,
			errs.WithMessage("%q is not a valid deployment name.", o.Name),
			errs.WithHint("Use lower case letters, digits and hyphens, starting with a letter (at most 63 characters)."))
	}
	dir, err := filepath.Abs(orDot(o.Dir))
	if err != nil {
		return gen.InitResult{}, errs.Wrap(gen.ErrUsageInvalid, err)
	}

	configYAML, err := configFor(o.Name)
	if err != nil {
		return gen.InitResult{}, err
	}
	loaded, err := config.Parse(configYAML, filepath.Join(dir, ConfigFile), func(string) string { return "" })
	if err != nil {
		return gen.InitResult{}, errs.Wrap(gen.ErrInternal, err) // the embedded example must be valid
	}
	dataDir := ResolveDataDir(dir, loaded.Config.Deployment.DataDir)

	files, err := plan(o, configYAML, dataDir, string(loaded.Config.Logging.Level))
	if err != nil {
		return gen.InitResult{}, err
	}

	if !o.Force {
		var existing []string
		for _, rel := range []string{ConfigFile, ComposeFile} {
			if exists(filepath.Join(dir, rel)) {
				existing = append(existing, rel)
			}
		}
		if len(existing) > 0 {
			return gen.InitResult{}, errs.New(gen.ErrDeploymentExists,
				errs.WithMessage("%s already holds a deployment (%s).", dir, strings.Join(existing, ", ")),
				errs.WithHint("Use --force to rewrite its files; existing secrets are kept."),
				errs.WithDetail("directory", dir), errs.WithDetail("files", existing))
		}
	}

	res := gen.InitResult{Deployment: o.Name, Directory: dir, DataDir: dataDir, DryRun: o.DryRun, Files: []gen.InitFile{}}
	for _, f := range files {
		path := filepath.Join(dir, filepath.FromSlash(f.rel))
		action := gen.InitResultFilesElemActionCreated
		if exists(path) {
			action = gen.InitResultFilesElemActionOverwritten
			if f.secret {
				action = gen.InitResultFilesElemActionKept
			}
		}
		res.Files = append(res.Files, gen.InitFile{Path: f.rel, Action: action})
		if o.DryRun || action == gen.InitResultFilesElemActionKept {
			continue
		}
		if err := writeFile(path, f.data, f.mode); err != nil {
			return res, errs.Wrap(gen.ErrInternal, err,
				errs.WithMessage("Could not write %s.", f.rel),
				errs.WithHint("Check that the folder is writable."), errs.WithDetail("path", path))
		}
	}
	if !o.DryRun {
		if err := os.MkdirAll(dataDir, 0o750); err != nil {
			return res, errs.Wrap(gen.ErrInternal, err,
				errs.WithMessage("Could not create the data folder %s.", dataDir),
				errs.WithHint("Check deployment.dataDir in starpath.yaml and the folder's permissions."))
		}
	}
	return res, nil
}

// plan lists every file init writes, in order.
func plan(o InitOptions, configYAML []byte, dataDir, logLevel string) ([]plannedFile, error) {
	files := []plannedFile{{rel: ConfigFile, data: configYAML, mode: 0o644}}
	b := bundle.Files()
	err := fs.WalkDir(b, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || path == "starpath.example.yaml" {
			return err
		}
		data, err := fs.ReadFile(b, path)
		if err != nil {
			return err
		}
		files = append(files, plannedFile{rel: path, data: data, mode: 0o644})
		return nil
	})
	if err != nil {
		return nil, errs.Wrap(gen.ErrInternal, err)
	}
	files = append(files, plannedFile{rel: EnvFile, data: EnvFor(o.Name, o.Version, dataDir, logLevel), mode: 0o644})
	for _, name := range Secrets {
		pw, err := secretValue(name)
		if err != nil {
			return nil, errs.Wrap(gen.ErrInternal, err)
		}
		files = append(files, plannedFile{rel: SecretsDir + "/" + name, data: []byte(pw), mode: 0o600, secret: true})
	}
	slices.SortStableFunc(files[1:], func(a, b plannedFile) int { return strings.Compare(a.rel, b.rel) })
	return files, nil
}

// configFor is the embedded starpath.example.yaml with deployment.name set.
func configFor(name string) ([]byte, error) {
	example, err := fs.ReadFile(bundle.Files(), "starpath.example.yaml")
	if err != nil {
		return nil, errs.Wrap(gen.ErrInternal, err)
	}
	const line = "\n  name: starpath\n"
	if bytes.Count(example, []byte(line)) != 1 {
		return nil, errs.New(gen.ErrInternal, errs.WithMessage("The embedded starpath.example.yaml has no single deployment name line."))
	}
	header := "# Written by `starpath init`. Edit it, then run `starpath config validate`.\n"
	return []byte(header + string(bytes.Replace(example, []byte(line), []byte("\n  name: "+name+"\n"), 1))), nil
}

// EnvFor is the .env beside compose.yaml (infra/compose/.env.example documents each
// variable). Nothing in it is secret.
func EnvFor(name, version, dataDir, logLevel string) []byte {
	if version == "" {
		version = "dev"
	}
	// Single quotes: Compose takes the value literally (Windows paths keep their backslashes).
	return fmt.Appendf(nil, "# Written by starpath from starpath.yaml; changes here are overwritten.\n"+
		"COMPOSE_PROJECT_NAME=%s\nSTARPATH_VERSION=%s\nSTARPATH_DATA_DIR='%s'\nSTARPATH_LOG_LEVEL=%s\n",
		name, version, dataDir, logLevel)
}

// ResolveDataDir makes deployment.dataDir absolute, relative to the deployment folder.
func ResolveDataDir(dir, dataDir string) string {
	if dataDir == "" {
		dataDir = "./data"
	}
	if !filepath.IsAbs(dataDir) {
		dataDir = filepath.Join(dir, dataDir)
	}
	return filepath.Clean(dataDir)
}

// secretValue is a new value for the named secret: an operator credential for
// operator_token, a password (newSecret) otherwise.
func secretValue(name string) (string, error) {
	if name == OperatorTokenSecret {
		return NewOperatorToken()
	}
	return newSecret()
}

// tokenAlphabet is the alphabet of a credential's prefix (M2 wave contract).
const tokenAlphabet = "abcdefghijklmnopqrstuvwxyz0123456789"

// NewOperatorToken is a new operator credential, sp_op_<prefix>_<secret>: a prefix of 8
// lower case letters and digits and a secret of 32 random bytes in unpadded base64url
// (M2 wave contract; packages/core authz parses it).
func NewOperatorToken() (string, error) {
	raw := make([]byte, 8+32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	prefix := make([]byte, 8)
	for i, b := range raw[:8] {
		prefix[i] = tokenAlphabet[int(b)%len(tokenAlphabet)]
	}
	return "sp_op_" + string(prefix) + "_" + base64.RawURLEncoding.EncodeToString(raw[8:]), nil
}

// EnsureOperatorToken writes secrets/operator_token when the deployment folder lacks it, as
// M1 deployments do, and returns the paths it wrote. It never replaces an existing secret
// and changes nothing else. Missing passwords are not recreated: a new one would lock the
// deployment out of its existing database.
func EnsureOperatorToken(dir string) ([]string, error) {
	var written []string
	for _, name := range []string{OperatorTokenSecret} {
		path := filepath.Join(dir, SecretsDir, name)
		if exists(path) {
			continue
		}
		v, err := secretValue(name)
		if err != nil {
			return written, errs.Wrap(gen.ErrInternal, err)
		}
		if err := writeFile(path, []byte(v), 0o600); err != nil {
			return written, errs.Wrap(gen.ErrInternal, err,
				errs.WithMessage("Could not write %s/%s.", SecretsDir, name),
				errs.WithHint("Check that the deployment folder is writable."), errs.WithDetail("path", path))
		}
		written = append(written, SecretsDir+"/"+name)
	}
	return written, nil
}

// newSecret is 32 random bytes as 64 hex characters: safe in URLs, shells and config files.
func newSecret() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// writeFile writes through a temporary file and renames it, so a failure never leaves a
// half-written file. Secret files (mode 0600) are created in a folder with mode 0700.
func writeFile(path string, data []byte, mode fs.FileMode) error {
	dirMode := fs.FileMode(0o755)
	if mode == 0o600 {
		dirMode = 0o700
	}
	if err := os.MkdirAll(filepath.Dir(path), dirMode); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(mode); err != nil && !errors.Is(err, errors.ErrUnsupported) {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func orDot(s string) string {
	if s == "" {
		return "."
	}
	return s
}
