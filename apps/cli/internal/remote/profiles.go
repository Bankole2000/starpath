package remote

import (
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/goccy/go-yaml"
	"github.com/zalando/go-keyring"

	"github.com/Bankole2000/starpath/packages/contracts/gen"
	"github.com/Bankole2000/starpath/packages/core/config"
	"github.com/Bankole2000/starpath/packages/core/errs"
	"github.com/Bankole2000/starpath/packages/core/secret"
)

// Named settings (AGENTS.md, Configurable TBDs).
const (
	// UserConfigVar names the user configuration file; by default it is
	// <user config dir>/starpath/config.yaml (os.UserConfigDir).
	UserConfigVar = "STARPATH_USER_CONFIG"
	// KeyringService is the OS credential store's service for profile credentials; the
	// account is the profile name (M2 wave contract).
	KeyringService = "starpath"
	// LocalProfile names the deployment folder's own target in results and errors.
	LocalProfile = "local"
	// OperatorTokenFile is the bootstrap operator credential in a deployment folder.
	OperatorTokenFile = "secrets/operator_token"
	// Defaults of starpath.yaml network.bindAddress and gateway.port (config.v1.json).
	DefaultBindAddress = "127.0.0.1"
	DefaultGatewayPort = 19480
)

// CredentialStore keeps each profile's credential: the OS credential store (Keyring), or a
// fake in tests. Get returns ErrNoCredential when the profile has none.
type CredentialStore interface {
	Get(profile string) (string, error)
	Set(profile, credential string) error
	Delete(profile string) error
}

// ErrNoCredential is a profile without a stored credential.
var ErrNoCredential = errors.New("no credential stored for this profile")

// Keyring is the OS credential store: Windows Credential Manager, the macOS Keychain, or
// the Secret Service (GNOME Keyring, KWallet) on Linux.
type Keyring struct{}

// Get returns the profile's credential.
func (Keyring) Get(profile string) (string, error) {
	v, err := keyring.Get(KeyringService, profile)
	if errors.Is(err, keyring.ErrNotFound) {
		return "", ErrNoCredential
	}
	if err != nil {
		return "", storeError(err)
	}
	return v, nil
}

// Set stores the profile's credential, replacing any it had.
func (Keyring) Set(profile, credential string) error {
	if err := keyring.Set(KeyringService, profile, credential); err != nil {
		return storeError(err)
	}
	return nil
}

// Delete removes the profile's credential; one that isn't there is not an error.
func (Keyring) Delete(profile string) error {
	if err := keyring.Delete(KeyringService, profile); err != nil && !errors.Is(err, keyring.ErrNotFound) {
		return storeError(err)
	}
	return nil
}

func storeError(err error) error {
	return errs.Wrap(gen.ErrHostCheckFailed, err,
		errs.WithMessage("The OS credential store can't be used."),
		errs.WithHint("On Linux, a Secret Service (GNOME Keyring or KWallet) must be running; on macOS and Windows, unlock your login keychain or credential manager."))
}

// Profiles is the user configuration file: each profile's gateway URL and the current
// profile. It never holds a credential.
type Profiles struct {
	Current  string                  `yaml:"current,omitempty"`
	Profiles map[string]ProfileEntry `yaml:"profiles,omitempty"`
}

// ProfileEntry is one profile in the file.
type ProfileEntry struct {
	URL string `yaml:"url"`
}

// UserConfigPath is STARPATH_USER_CONFIG, or config.yaml in the user's configuration
// folder for starpath.
func UserConfigPath(getenv func(string) string) (string, error) {
	if p := getenv(UserConfigVar); p != "" {
		return p, nil
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", errs.Wrap(gen.ErrConfigNotFound, err,
			errs.WithMessage("The user configuration folder is unknown."),
			errs.WithHint("Set "+UserConfigVar+" to the path of the CLI's configuration file."))
	}
	return filepath.Join(dir, "starpath", "config.yaml"), nil
}

// LoadProfiles reads the user configuration file; a missing file is no profiles.
func LoadProfiles(path string) (Profiles, error) {
	var p Profiles
	raw, err := os.ReadFile(path) //nolint:gosec // the user configuration file, from STARPATH_USER_CONFIG or the user config folder
	if errors.Is(err, fs.ErrNotExist) {
		return Profiles{Profiles: map[string]ProfileEntry{}}, nil
	}
	if err != nil {
		return p, errs.Wrap(gen.ErrConfigInvalid, err, errs.WithMessage("%s can't be read.", path))
	}
	if err := yaml.Unmarshal(raw, &p); err != nil {
		return p, errs.Wrap(gen.ErrConfigInvalid, err,
			errs.WithMessage("%s is not a valid CLI configuration file.", path),
			errs.WithHint("Fix or remove it; it holds only profile names and URLs."))
	}
	if p.Profiles == nil {
		p.Profiles = map[string]ProfileEntry{}
	}
	return p, nil
}

// Save writes the file (mode 0600, through a temporary file).
func (p Profiles) Save(path string) error {
	out, err := yaml.Marshal(p)
	if err != nil {
		return errs.Wrap(gen.ErrInternal, err)
	}
	data := append([]byte("# Written by `starpath profile`. Credentials are in the OS credential store, never here.\n"), out...)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return writeErr(path, err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".config.yaml.tmp-*")
	if err != nil {
		return writeErr(path, err)
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return writeErr(path, err)
	}
	if err := tmp.Chmod(0o600); err != nil && !errors.Is(err, errors.ErrUnsupported) {
		_ = tmp.Close()
		return writeErr(path, err)
	}
	if err := tmp.Close(); err != nil {
		return writeErr(path, err)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return writeErr(path, err)
	}
	return nil
}

func writeErr(path string, err error) error {
	return errs.Wrap(gen.ErrInternal, err, errs.WithMessage("Could not write %s.", path),
		errs.WithHint("Check that the folder is writable, or set "+UserConfigVar+"."))
}

// List is the profiles by name.
func (p Profiles) List() gen.ProfileList {
	names := make([]string, 0, len(p.Profiles))
	for n := range p.Profiles {
		names = append(names, n)
	}
	sort.Strings(names)
	out := gen.ProfileList{Profiles: []gen.Profile{}}
	for _, n := range names {
		out.Profiles = append(out.Profiles, p.Profile(n))
	}
	return out
}

// Profile describes one profile.
func (p Profiles) Profile(name string) gen.Profile {
	return gen.Profile{Name: name, URL: p.Profiles[name].URL, Current: p.Current == name}
}

var namePattern = regexp.MustCompile(`^[a-z][a-z0-9-]{0,62}$`)

// CheckName returns USAGE_INVALID for a name profile.v1.json doesn't allow.
func CheckName(name string) error {
	if !namePattern.MatchString(name) {
		return errs.New(gen.ErrUsageInvalid,
			errs.WithMessage("%q is not a valid profile name.", name),
			errs.WithHint("Use lower case letters, digits and hyphens, starting with a letter (at most 63 characters)."))
	}
	return nil
}

// NormalizeURL checks a gateway URL (http or https, a host, no credentials, query or
// fragment) and returns it without a trailing slash.
func NormalizeURL(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil ||
		u.RawQuery != "" || u.Fragment != "" {
		return "", errs.New(gen.ErrUsageInvalid,
			errs.WithMessage("%q is not a gateway URL.", raw),
			errs.WithHint("Use http:// or https:// and the gateway's host, e.g. https://starpath.example.com; never put a credential in the URL."))
	}
	return strings.TrimRight(u.String(), "/"), nil
}

// Cleartext reports whether a gateway URL sends the credential unencrypted to another
// host: plain http to anything but a loopback address or localhost.
func Cleartext(gatewayURL string) bool {
	u, err := url.Parse(gatewayURL)
	if err != nil || u.Scheme != "http" {
		return false
	}
	host := u.Hostname()
	if strings.EqualFold(host, "localhost") {
		return false
	}
	ip := net.ParseIP(host)
	return ip == nil || !ip.IsLoopback()
}

// Target is where a command sends its requests: a named profile, or the local deployment.
type Target struct {
	// Profile is the profile's name, or LocalProfile.
	Profile    string
	URL        string
	Credential string
}

// Client returns a gateway client for t.
func (t Target) Client(version string) *Client {
	return &Client{BaseURL: t.URL, Credential: t.Credential, Version: version}
}

// ResolveOptions say how a command chooses its target.
type ResolveOptions struct {
	// Profile is --profile.
	Profile string
	// ConfigPath is starpath.yaml (--config, or ./starpath.yaml).
	ConfigPath string
	// ConfigExplicit says ConfigPath was given (--config): then it must exist, so a mistyped
	// path never falls through to the current profile.
	ConfigExplicit bool
	// UserConfig is the user configuration file (UserConfigPath).
	UserConfig string
	Store      CredentialStore
	Getenv     func(string) string
}

// Resolve chooses the target (M2 wave contract, CLI remote mode):
//  1. --profile <name>: that profile, with its credential from the credential store;
//  2. otherwise, in a deployment folder (starpath.yaml exists): the local deployment,
//     http://<network.bindAddress>:<gateway.port> with secrets/operator_token;
//  3. otherwise, the current profile (`starpath profile use`);
//  4. otherwise CONFIG_NOT_FOUND.
//
// An explicit --config that doesn't exist, or a starpath.yaml that can't be checked, is an
// error rather than a reason to use the current profile.
func Resolve(o ResolveOptions) (Target, error) {
	if o.Profile != "" {
		return named(o, o.Profile)
	}
	_, err := os.Stat(o.ConfigPath)
	switch {
	case err == nil:
		return Local(o.ConfigPath, o.Getenv)
	case !errors.Is(err, fs.ErrNotExist):
		return Target{}, errs.Wrap(gen.ErrConfigInvalid, err,
			errs.WithMessage("%s can't be read.", o.ConfigPath),
			errs.WithDetail("path", o.ConfigPath))
	case o.ConfigExplicit:
		return Target{}, errs.New(gen.ErrConfigNotFound,
			errs.WithMessage("%s does not exist.", o.ConfigPath),
			errs.WithHint("Check the --config path, or leave it out to use --profile or the current profile."),
			errs.WithDetail("path", o.ConfigPath))
	}
	p, err := LoadProfiles(o.UserConfig)
	if err != nil {
		return Target{}, err
	}
	if p.Current != "" {
		return named(o, p.Current)
	}
	return Target{}, errs.New(gen.ErrConfigNotFound,
		errs.WithMessage("There is no deployment folder here and no current profile."),
		errs.WithHint("Run the command in a deployment folder, pass --profile <name>, or add one with `starpath profile add <name> --url <gateway URL>`."))
}

func named(o ResolveOptions, name string) (Target, error) {
	p, err := LoadProfiles(o.UserConfig)
	if err != nil {
		return Target{}, err
	}
	entry, ok := p.Profiles[name]
	if !ok {
		return Target{}, errs.New(gen.ErrUsageInvalid,
			errs.WithMessage("There is no profile named %q.", name),
			errs.WithHint("Run `starpath profile list` to see the profiles, or `starpath profile add` to add one."),
			errs.WithDetail("profile", name))
	}
	cred, err := o.Store.Get(name)
	if errors.Is(err, ErrNoCredential) {
		return Target{}, errs.New(gen.ErrAuthUnauthenticated,
			errs.WithMessage("Profile %q has no credential in the OS credential store.", name),
			errs.WithHint("Add it again with `starpath profile add "+name+" --url "+entry.URL+"`."),
			errs.WithDetail("profile", name))
	}
	if err != nil {
		return Target{}, err
	}
	return Target{Profile: name, URL: entry.URL, Credential: cred}, nil
}

// Local is the deployment folder's target: its gateway on network.bindAddress and
// gateway.port, with the bootstrap operator credential in secrets/operator_token.
func Local(configPath string, getenv func(string) string) (Target, error) {
	loaded, err := config.Load(configPath, getenv)
	if err != nil {
		return Target{}, err
	}
	host := DefaultBindAddress
	if n := loaded.Config.Network; n != nil && n.BindAddress != "" && n.BindAddress != "0.0.0.0" && n.BindAddress != "::" {
		host = n.BindAddress
	}
	port := DefaultGatewayPort
	if g := loaded.Config.Gateway; g != nil && g.Port != 0 {
		port = g.Port
	}
	tokenPath := filepath.Join(filepath.Dir(loaded.Path), filepath.FromSlash(OperatorTokenFile))
	token, err := secret.ReadFile(tokenPath)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return Target{}, errs.Wrap(gen.ErrConfigInvalid, err,
			errs.WithMessage("%s can't be read, or is empty.", OperatorTokenFile),
			errs.WithHint("Check the file's permissions; delete it and run `starpath up` to write a new operator credential."),
			errs.WithDetail("path", tokenPath))
	}
	if err != nil {
		return Target{}, errs.New(gen.ErrConfigNotFound,
			errs.WithMessage("The deployment has no %s.", OperatorTokenFile),
			errs.WithHint("Run `starpath up` in the deployment folder; it writes the operator credential when it is missing."),
			errs.WithDetail("path", tokenPath))
	}
	return Target{Profile: LocalProfile, URL: fmt.Sprintf("http://%s", net.JoinHostPort(host, strconv.Itoa(port))), Credential: token}, nil
}
