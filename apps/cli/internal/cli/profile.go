package cli

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/Bankole2000/starpath/apps/cli/internal/remote"
	"github.com/Bankole2000/starpath/packages/contracts/gen"
	"github.com/Bankole2000/starpath/packages/core/errs"
)

// credentialPattern is a Starpath credential, sp_<op|app|agt>_<prefix>_<secret> (M2 wave
// contract). The gateway decides whether it is valid; this only catches pasting mistakes.
var credentialPattern = regexp.MustCompile(`^sp_(op|app|agt)_[a-z0-9]{8}_[A-Za-z0-9_-]{43}$`)

// store is the credential store: Env.Credentials, or the OS credential store.
func (a *App) store() remote.CredentialStore {
	if a.Env.Credentials != nil {
		return a.Env.Credentials
	}
	return remote.Keyring{}
}

func (a *App) userConfig() (string, remote.Profiles, error) {
	path, err := remote.UserConfigPath(a.Env.Getenv)
	if err != nil {
		return "", remote.Profiles{}, err
	}
	p, err := remote.LoadProfiles(path)
	return path, p, err
}

func newProfileCmd(app *App) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "profile",
		Short: "Manage the remote deployments the CLI talks to through their gateways",
		Long: "A profile is a remote deployment: its gateway URL, in the CLI's configuration file\n" +
			"(" + remote.UserConfigVar + " or the user configuration folder), and a credential, in the OS\n" +
			"credential store (service " + remote.KeyringService + "), never in a file.\n" +
			"In a deployment folder, commands use that deployment's gateway and operator credential;\n" +
			"elsewhere they use --profile <name> or the profile chosen with `starpath profile use`.",
		Args: noArgs,
	}
	cmd.AddCommand(newProfileAddCmd(app), newProfileListCmd(app), newProfileUseCmd(app), newProfileRemoveCmd(app))
	return cmd
}

func newProfileAddCmd(app *App) *cobra.Command {
	var rawURL string
	var force, noCheck bool
	cmd := &cobra.Command{
		Use:   "add <name> --url <gateway URL>",
		Short: "Add a profile; the credential is read from a prompt or from stdin, never from a flag",
		Long: "Add a remote deployment. The credential (sp_…) is asked for without echo on a terminal,\n" +
			"or read from stdin otherwise (e.g. `starpath profile add prod --url https://… < cred.txt`).\n" +
			"It is checked with the gateway (GET /v1/whoami) unless --no-check, then stored in the OS\n" +
			"credential store. With --dry-run nothing is stored.",
		Args: exactArgs(1, "a profile name"),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := args[0]
			if err := remote.CheckName(name); err != nil {
				return err
			}
			if rawURL == "" {
				return errs.New(gen.ErrUsageInvalid, errs.WithMessage("--url is required."),
					errs.WithHint("Give the gateway's URL, e.g. --url https://starpath.example.com."))
			}
			url, err := remote.NormalizeURL(rawURL)
			if err != nil {
				return err
			}
			path, profiles, err := app.userConfig()
			if err != nil {
				return err
			}
			if _, exists := profiles.Profiles[name]; exists && !force {
				return errs.New(gen.ErrUsageInvalid,
					errs.WithMessage("Profile %q already exists.", name),
					errs.WithHint("Use --force to replace its URL and credential, or `starpath profile remove "+name+"` first."))
			}
			if remote.Cleartext(url) {
				app.Out.Warnf("%s uses plain http: the credential travels unencrypted. Use https unless the network is private.", url)
			}
			cred, err := app.readCredential(name)
			if err != nil {
				return err
			}
			res := gen.Profile{Name: name, URL: url, Current: profiles.Current == name}
			if !noCheck {
				client := (&remote.Target{Profile: name, URL: url, Credential: cred}).Client(app.Env.Build.Version)
				if meta, err := client.Meta(cmd.Context()); err == nil {
					if w := remote.CheckVersion(app.Env.Build.Version, meta); w != "" {
						app.Out.Warnf("%s", w)
					}
				}
				who, err := client.Whoami(cmd.Context())
				if err != nil {
					return err
				}
				res.Whoami = &who
			}
			if app.Globals.DryRun {
				app.Out.Infof("Dry run: profile %q was not stored.", name)
				return app.Out.Result(res, profileHuman(res, "Would add"))
			}
			store := app.store()
			// With --force, keep the old credential so a failed save can put it back:
			// credentials are shown only once.
			previous, prevErr := store.Get(name)
			if err := store.Set(name, cred); err != nil {
				return err
			}
			profiles.Profiles[name] = remote.ProfileEntry{URL: url}
			if err := profiles.Save(path); err != nil {
				// Keep the store and the file in step.
				if prevErr == nil {
					_ = store.Set(name, previous)
				} else {
					_ = store.Delete(name)
				}
				return err
			}
			return app.Out.Result(res, profileHuman(res, "Added"))
		},
	}
	cmd.Flags().StringVar(&rawURL, "url", "", "the gateway's URL, e.g. https://starpath.example.com")
	cmd.Flags().BoolVar(&force, "force", false, "replace an existing profile's URL and credential")
	cmd.Flags().BoolVar(&noCheck, "no-check", false, "store the profile without checking the credential with the gateway")
	return cmd
}

// readCredential asks for the credential without echo on a terminal, or reads the first
// line of stdin. It never comes from a flag, so it stays out of shell history and process
// lists. Stdin that is a terminal is never read plainly, since that would echo the
// credential: with --json or redirected stdout the prompt still runs (it goes to stderr),
// and with --non-interactive the command refuses.
func (a *App) readCredential(name string) (string, error) {
	var cred string
	if a.Env.StdinTTY {
		if a.Globals.NonInteractive || a.Env.ReadSecret == nil {
			return "", errs.New(gen.ErrUsageInvalid,
				errs.WithMessage("The credential can't be asked for with --non-interactive."),
				errs.WithHint("Pipe it on stdin: `starpath profile add <name> --url <URL> < credential.txt`."))
		}
		v, err := a.Env.ReadSecret(fmt.Sprintf("Credential for %s (sp_…): ", name))
		if err != nil {
			return "", errs.Wrap(gen.ErrUsageInvalid, err, errs.WithMessage("The credential could not be read."))
		}
		cred = v
	} else {
		if a.Env.Stdin == nil {
			return "", noCredential()
		}
		line, err := bufio.NewReader(io.LimitReader(a.Env.Stdin, 4096)).ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return "", errs.Wrap(gen.ErrUsageInvalid, err, errs.WithMessage("The credential could not be read from stdin."))
		}
		cred = line
	}
	cred = strings.TrimSpace(cred)
	if cred == "" {
		return "", noCredential()
	}
	if !credentialPattern.MatchString(cred) {
		return "", errs.New(gen.ErrUsageInvalid,
			errs.WithMessage("That is not a Starpath credential."),
			errs.WithHint("A credential looks like sp_app_<8 letters or digits>_<43 characters>; copy it whole."))
	}
	return cred, nil
}

func noCredential() error {
	return errs.New(gen.ErrUsageInvalid,
		errs.WithMessage("No credential was given."),
		errs.WithHint("Type it at the prompt, or pipe it on stdin: `starpath profile add <name> --url <URL> < credential.txt`."))
}

func newProfileListCmd(app *App) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List the profiles and which one is current (no credentials)",
		Args:  noArgs,
		RunE: func(*cobra.Command, []string) error {
			_, profiles, err := app.userConfig()
			if err != nil {
				return err
			}
			list := profiles.List()
			return app.Out.Result(list, func(w io.Writer) error {
				if len(list.Profiles) == 0 {
					_, err := io.WriteString(w, "No profiles. Add one with `starpath profile add <name> --url <gateway URL>`.\n")
					return err
				}
				tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
				_, _ = fmt.Fprintln(tw, "NAME\tURL\tCURRENT")
				for _, p := range list.Profiles {
					current := ""
					if p.Current {
						current = "yes"
					}
					_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\n", p.Name, p.URL, current)
				}
				return tw.Flush()
			})
		},
	}
}

func newProfileUseCmd(app *App) *cobra.Command {
	return &cobra.Command{
		Use:   "use <name>",
		Short: "Make a profile current: commands outside a deployment folder use it without --profile",
		Args:  exactArgs(1, "a profile name"),
		RunE: func(_ *cobra.Command, args []string) error {
			name := args[0]
			path, profiles, err := app.userConfig()
			if err != nil {
				return err
			}
			if _, ok := profiles.Profiles[name]; !ok {
				return unknownProfile(name)
			}
			profiles.Current = name
			res := profiles.Profile(name)
			if app.Globals.DryRun {
				return app.Out.Result(res, profileHuman(res, "Would use"))
			}
			if err := profiles.Save(path); err != nil {
				return err
			}
			return app.Out.Result(res, profileHuman(res, "Using"))
		},
	}
}

func newProfileRemoveCmd(app *App) *cobra.Command {
	return &cobra.Command{
		Use:   "remove <name>",
		Short: "Remove a profile and its credential from the OS credential store",
		Args:  exactArgs(1, "a profile name"),
		RunE: func(_ *cobra.Command, args []string) error {
			name := args[0]
			path, profiles, err := app.userConfig()
			if err != nil {
				return err
			}
			if _, ok := profiles.Profiles[name]; !ok {
				return unknownProfile(name)
			}
			res := profiles.Profile(name)
			res.Current = false
			if app.Globals.DryRun {
				return app.Out.Result(res, profileHuman(res, "Would remove"))
			}
			if err := app.store().Delete(name); err != nil {
				return err
			}
			delete(profiles.Profiles, name)
			if profiles.Current == name {
				profiles.Current = ""
			}
			if err := profiles.Save(path); err != nil {
				return err
			}
			return app.Out.Result(res, profileHuman(res, "Removed"))
		},
	}
}

func unknownProfile(name string) error {
	return errs.New(gen.ErrUsageInvalid,
		errs.WithMessage("There is no profile named %q.", name),
		errs.WithHint("Run `starpath profile list` to see the profiles."),
		errs.WithDetail("profile", name))
}

func profileHuman(p gen.Profile, verb string) func(io.Writer) error {
	return func(w io.Writer) error {
		var b strings.Builder
		fmt.Fprintf(&b, "%s profile %q (%s)", verb, p.Name, p.URL)
		if p.Current {
			b.WriteString(", current")
		}
		b.WriteString("\n")
		if p.Whoami != nil {
			fmt.Fprintf(&b, "Authenticated as %s %s", p.Whoami.PrincipalType, p.Whoami.PrincipalID)
			if p.Whoami.Name != nil {
				fmt.Fprintf(&b, " (%s)", *p.Whoami.Name)
			}
			fmt.Fprintf(&b, " with %d scopes.\n", len(p.Whoami.Scopes))
		}
		_, err := io.WriteString(w, b.String())
		return err
	}
}

// exactArgs requires n arguments, as a usage error naming what is missing.
func exactArgs(n int, what string) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		if len(args) == n {
			return nil
		}
		return errs.New(gen.ErrUsageInvalid,
			errs.WithMessage("%q takes %s.", cmd.CommandPath(), what),
			errs.WithHint("Run `"+cmd.CommandPath()+" --help` for its usage."))
	}
}
