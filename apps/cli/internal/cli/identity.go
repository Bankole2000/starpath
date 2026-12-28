package cli

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/Bankole2000/starpath/apps/cli/internal/remote"
	"github.com/Bankole2000/starpath/packages/contracts/gen"
	"github.com/Bankole2000/starpath/packages/core/errs"
)

// The identity commands (TASK-024): applications, their credentials ("keys") and agents,
// through the gateway (M2 wave contract, REST endpoints). Every one uses the target that
// remote.Resolve chooses: --profile, the deployment folder, or the current profile.

// versionCheckTimeout bounds the /v1/meta request of the minimum-version check, so a slow
// gateway delays a command by at most this long.
const versionCheckTimeout = 3 * time.Second

// gateway is the client of the target the command uses. It warns (on stderr) when the
// gateway's /v1/meta says this CLI is older than it supports; a gateway that can't say is
// left to the command's own request to report.
func (a *App) gateway(ctx context.Context) (*remote.Client, error) {
	c, err := a.resolveGateway()
	if err != nil {
		return nil, err
	}
	a.checkVersion(ctx, c)
	return c, nil
}

func (a *App) checkVersion(ctx context.Context, c *remote.Client) {
	ctx, cancel := context.WithTimeout(ctx, versionCheckTimeout)
	defer cancel()
	meta, err := c.Meta(ctx)
	if err != nil {
		a.Out.Debugf("The version check was skipped: %v", err)
		return
	}
	if w := remote.CheckVersion(a.Env.Build.Version, meta); w != "" {
		a.Out.Warnf("%s", w)
	}
}

// resolveGateway is the client of the target the command uses, without the version check.
func (a *App) resolveGateway() (*remote.Client, error) {
	t, err := a.target()
	if err != nil {
		return nil, err
	}
	a.Out.Debugf("Using %s (%s).", t.Profile, t.URL)
	return t.Client(a.Env.Build.Version), nil
}

// target is the gateway the command uses (remote.Resolve).
func (a *App) target() (remote.Target, error) {
	userConfig, err := remote.UserConfigPath(a.Env.Getenv)
	if err != nil {
		return remote.Target{}, err
	}
	return remote.Resolve(remote.ResolveOptions{
		Profile:        a.Globals.Profile,
		ConfigPath:     a.configPath(),
		ConfigExplicit: a.Globals.Config != "",
		UserConfig:     userConfig,
		Store:          a.store(),
		Getenv:         a.Env.Getenv,
	})
}

// gatewayCmd marks cmd as one that uses a gateway, so it takes --profile.
func gatewayCmd(cmd *cobra.Command) *cobra.Command {
	if cmd.Annotations == nil {
		cmd.Annotations = map[string]string{}
	}
	cmd.Annotations[UsesGateway] = "true"
	return cmd
}

var uuidPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// scopes turns flag values ("a,b" or repeated flags) into scopes.
func scopes(values []string) []gen.Scope {
	out := make([]gen.Scope, 0, len(values))
	for _, v := range values {
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, gen.Scope(v))
		}
	}
	return out
}

func joinScopes(s []gen.Scope) string {
	if len(s) == 0 {
		return "-"
	}
	parts := make([]string, len(s))
	for i, v := range s {
		parts[i] = string(v)
	}
	return strings.Join(parts, ",")
}

// pageQuery is ?limit=&cursor= when set.
func pageQuery(q url.Values, limit int, cursor string) url.Values {
	if limit > 0 {
		q.Set("limit", fmt.Sprint(limit))
	}
	if cursor != "" {
		q.Set("cursor", cursor)
	}
	return q
}

func withQuery(path string, q url.Values) string {
	if len(q) == 0 {
		return path
	}
	return path + "?" + q.Encode()
}

// findApplication returns the application named by ref, an ID or a name. A name is looked
// up through the applications the caller may list.
func findApplication(ctx context.Context, c *remote.Client, ref string) (gen.Application, error) {
	var app gen.Application
	if uuidPattern.MatchString(ref) {
		err := c.Do(ctx, http.MethodGet, "/v1/applications/"+url.PathEscape(ref), nil, &app)
		return app, err
	}
	cursor := ""
	for {
		var page gen.ApplicationList
		if err := c.Do(ctx, http.MethodGet, withQuery("/v1/applications", pageQuery(url.Values{}, 0, cursor)), nil, &page); err != nil {
			return app, err
		}
		for _, a := range page.Items {
			if a.Name == ref {
				return a, nil
			}
		}
		if page.NextCursor == nil {
			return app, errs.New(gen.ErrNotFound, errs.WithMessage("There is no application named %q.", ref),
				errs.WithHint("Run `starpath apps list` to see the applications."), errs.WithDetail("application", ref))
		}
		cursor = *page.NextCursor
	}
}

// findAgent returns the agent named by ref, an ID or a name (which must be unambiguous).
func findAgent(ctx context.Context, c *remote.Client, ref string) (gen.Agent, error) {
	var ag gen.Agent
	if uuidPattern.MatchString(ref) {
		err := c.Do(ctx, http.MethodGet, "/v1/agents/"+url.PathEscape(ref), nil, &ag)
		return ag, err
	}
	var found []gen.Agent
	cursor := ""
	for {
		var page gen.AgentList
		if err := c.Do(ctx, http.MethodGet, withQuery("/v1/agents", pageQuery(url.Values{}, 0, cursor)), nil, &page); err != nil {
			return ag, err
		}
		for _, a := range page.Items {
			if a.Name == ref {
				found = append(found, a)
			}
		}
		if page.NextCursor == nil {
			break
		}
		cursor = *page.NextCursor
	}
	switch len(found) {
	case 1:
		return found[0], nil
	case 0:
		return ag, errs.New(gen.ErrNotFound, errs.WithMessage("There is no agent named %q.", ref),
			errs.WithHint("Run `starpath agents list` to see the agents."), errs.WithDetail("agent", ref))
	}
	return ag, errs.New(gen.ErrUsageInvalid, errs.WithMessage("%d agents are named %q.", len(found), ref),
		errs.WithHint("Name the agent by its ID (`starpath agents list`)."), errs.WithDetail("agent", ref))
}

// ---------- apps ----------

func newAppsCmd(app *App) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "apps",
		Short: "Manage the applications that use Starpath, their permissions and their credentials",
		Long: "Applications are Starpath's clients. Each has capabilities (the scopes its credentials and\n" +
			"agents may hold), a rate limit and a status. Creating and changing them is for operators.",
		Args: noArgs,
	}
	cmd.AddCommand(newAppsCreateCmd(app), newAppsListCmd(app), newAppsPermissionsCmd(app), newAppsKeysCmd(app))
	return cmd
}

func rateLimitFlags(cmd *cobra.Command, rps, burst *int) {
	cmd.Flags().IntVar(rps, "rps", 0, "requests per second for each of its credentials (0: the deployment default)")
	cmd.Flags().IntVar(burst, "burst", 0, "requests a credential may send at once (0: the deployment default)")
}

// checkRateLimit refuses negative --rps and --burst, before any request is made.
func checkRateLimit(rps, burst int) error {
	if rps < 0 || burst < 0 {
		return errs.New(gen.ErrUsageInvalid, errs.WithMessage("--rps and --burst must not be negative."))
	}
	return nil
}

// rateLimit is the rate limit to send: base (the application's current one, or nil) with the
// flags given laid over it, so changing one value keeps the other. A 0 leaves that value
// out, which means the deployment default (the contract allows no 0). Nil when neither flag
// is given.
func rateLimit(cmd *cobra.Command, base *gen.RateLimit, rps, burst int) *gen.RateLimit {
	if !cmd.Flags().Changed("rps") && !cmd.Flags().Changed("burst") {
		return nil
	}
	rl := &gen.RateLimit{}
	if base != nil {
		rl.Rps, rl.Burst = base.Rps, base.Burst
	}
	set := func(name string, v int, field **int) {
		if !cmd.Flags().Changed(name) {
			return
		}
		if v == 0 {
			*field = nil
			return
		}
		*field = &v
	}
	set("rps", rps, &rl.Rps)
	set("burst", burst, &rl.Burst)
	return rl
}

func newAppsCreateCmd(app *App) *cobra.Command {
	var caps []string
	var rps, burst int
	cmd := &cobra.Command{
		Use:   "create <name> [--capability <scope>]... [--rps N] [--burst N]",
		Short: "Create an application (operators)",
		Args:  oneArg("an application name"),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := checkRateLimit(rps, burst); err != nil {
				return err
			}
			in := gen.ApplicationCreate{Name: args[0], Capabilities: scopes(caps), RateLimit: rateLimit(cmd, nil, rps, burst)}
			if app.Globals.DryRun {
				app.Out.Infof("Dry run: application %q was not created.", in.Name)
				return app.Out.Result(in, func(w io.Writer) error {
					_, err := fmt.Fprintf(w, "Would create application %s with capabilities %s.\n", in.Name, joinScopes(in.Capabilities))
					return err
				})
			}
			c, err := app.gateway(cmd.Context())
			if err != nil {
				return err
			}
			var out gen.Application
			if err := c.Do(cmd.Context(), http.MethodPost, "/v1/applications", in, &out); err != nil {
				return err
			}
			return app.Out.Result(out, applicationHuman(out, "Created"))
		},
	}
	cmd.Flags().StringSliceVar(&caps, "capability", nil, "a scope its credentials and agents may hold (repeat, or separate with commas)")
	rateLimitFlags(cmd, &rps, &burst)
	return gatewayCmd(cmd)
}

func applicationHuman(a gen.Application, verb string) func(io.Writer) error {
	return func(w io.Writer) error {
		tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
		if verb != "" {
			_, _ = fmt.Fprintf(tw, "%s application %s.\n", verb, a.Name)
		}
		_, _ = fmt.Fprintf(tw, "ID\t%s\nName\t%s\nStatus\t%s\nCapabilities\t%s\nRate limit\t%s\nCreated\t%s\n",
			a.ID, a.Name, a.Status, joinScopes(a.Capabilities), rateLimitText(a.RateLimit), a.CreatedAt.Format(time.RFC3339))
		return tw.Flush()
	}
}

func rateLimitText(rl *gen.RateLimit) string {
	if rl == nil || (rl.Rps == nil && rl.Burst == nil) {
		return "deployment default"
	}
	part := func(v *int) string {
		if v == nil {
			return "default"
		}
		return fmt.Sprint(*v)
	}
	return part(rl.Rps) + "/s, burst " + part(rl.Burst)
}

func newAppsListCmd(app *App) *cobra.Command {
	var limit int
	var cursor string
	cmd := &cobra.Command{
		Use:   "list [--limit N] [--cursor C]",
		Short: "List the applications you may see",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := app.gateway(cmd.Context())
			if err != nil {
				return err
			}
			var out gen.ApplicationList
			if err := c.Do(cmd.Context(), http.MethodGet, withQuery("/v1/applications", pageQuery(url.Values{}, limit, cursor)), nil, &out); err != nil {
				return err
			}
			return app.Out.Result(out, func(w io.Writer) error {
				if len(out.Items) == 0 {
					_, err := io.WriteString(w, "No applications. Create one with `starpath apps create <name>`.\n")
					return err
				}
				tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
				_, _ = fmt.Fprintln(tw, "NAME\tID\tSTATUS\tCAPABILITIES\tRATE LIMIT")
				for _, a := range out.Items {
					_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", a.Name, a.ID, a.Status, joinScopes(a.Capabilities), rateLimitText(a.RateLimit))
				}
				if err := tw.Flush(); err != nil {
					return err
				}
				return nextPage(w, out.NextCursor)
			})
		},
	}
	listFlags(cmd, &limit, &cursor)
	return gatewayCmd(cmd)
}

// listFlags adds --limit and --cursor; a negative --limit is a usage error before any
// request is made.
func listFlags(cmd *cobra.Command, limit *int, cursor *string) {
	cmd.Flags().IntVar(limit, "limit", 0, "most results to show (0: the gateway's default)")
	cmd.Flags().StringVar(cursor, "cursor", "", "continue after the previous page (its nextCursor)")
	cmd.PreRunE = func(*cobra.Command, []string) error {
		if *limit < 0 {
			return errs.New(gen.ErrUsageInvalid, errs.WithMessage("--limit must not be negative."))
		}
		return nil
	}
}

func nextPage(w io.Writer, next *string) error {
	if next == nil {
		return nil
	}
	_, err := fmt.Fprintf(w, "More results: add --cursor %s\n", *next)
	return err
}

func newAppsPermissionsCmd(app *App) *cobra.Command {
	var caps []string
	var rps, burst int
	var status string
	cmd := &cobra.Command{
		Use:   "permissions <application> [--set-capabilities <scopes>] [--rps N] [--burst N] [--status S]",
		Short: "Show an application's capabilities, rate limit and status, or change them (operators)",
		Long: "Without flags it shows them. --set-capabilities replaces the capabilities (an empty value\n" +
			"removes them all); --rps and --burst set the rate limit; --status is active, suspended or\n" +
			"retired. Changes apply from each credential's next request. <application> is an ID or a name.",
		Args: oneArg("an application ID or name"),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := checkRateLimit(rps, burst); err != nil {
				return err
			}
			if cmd.Flags().Changed("status") {
				switch status {
				case "active", "suspended", "retired":
				default:
					return errs.New(gen.ErrUsageInvalid, errs.WithMessage("--status must be active, suspended or retired."))
				}
			}
			c, err := app.gateway(cmd.Context())
			if err != nil {
				return err
			}
			a, err := findApplication(cmd.Context(), c, args[0])
			if err != nil {
				return err
			}
			patch := map[string]any{}
			proposed := a
			if cmd.Flags().Changed("set-capabilities") {
				proposed.Capabilities = scopes(caps)
				patch["capabilities"] = proposed.Capabilities
			}
			if rl := rateLimit(cmd, a.RateLimit, rps, burst); rl != nil {
				proposed.RateLimit = rl
				patch["rateLimit"] = rl
			}
			if cmd.Flags().Changed("status") {
				proposed.Status = gen.ApplicationStatus(status)
				patch["status"] = status
			}
			if len(patch) == 0 {
				return app.Out.Result(a, applicationHuman(a, ""))
			}
			if app.Globals.DryRun {
				// --json prints the change that would be sent; the table shows the result.
				app.Out.Infof("Dry run: application %q was not changed.", a.Name)
				return app.Out.Result(patch, applicationHuman(proposed, "Would change"))
			}
			var out gen.Application
			if err := c.Do(cmd.Context(), http.MethodPatch, "/v1/applications/"+url.PathEscape(a.ID), patch, &out); err != nil {
				return err
			}
			return app.Out.Result(out, applicationHuman(out, "Changed"))
		},
	}
	cmd.Flags().StringSliceVar(&caps, "set-capabilities", nil, "the application's new capabilities, separated with commas")
	rateLimitFlags(cmd, &rps, &burst)
	cmd.Flags().StringVar(&status, "status", "", "active, suspended or retired")
	return gatewayCmd(cmd)
}

// ---------- apps keys ----------

func newAppsKeysCmd(app *App) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "keys",
		Short: "Issue, list and revoke an application's credentials",
		Long: "A credential (sp_app_…) is how an application calls Starpath. Its secret is shown once, when\n" +
			"it is created, and only its hash is stored.",
		Args: noArgs,
	}
	cmd.AddCommand(newKeysCreateCmd(app), newKeysListCmd(app), newKeysRevokeCmd(app))
	return cmd
}

func newKeysCreateCmd(app *App) *cobra.Command {
	var scopeFlags []string
	var expires string
	cmd := &cobra.Command{
		Use:   "create <application> [--scope <scope>]... [--expires-at <time>]",
		Short: "Issue a credential for an application; its secret is printed once",
		Long: "Without --scope the credential gets all the application's capabilities. --expires-at is an\n" +
			"RFC 3339 time (default: CREDENTIAL_DEFAULT_TTL_DAYS from now, set by the deployment).",
		Args: oneArg("an application ID or name"),
		RunE: func(cmd *cobra.Command, args []string) error {
			var expiresAt *time.Time
			if expires != "" {
				t, err := time.Parse(time.RFC3339, expires)
				if err != nil {
					return errs.New(gen.ErrUsageInvalid, errs.WithMessage("--expires-at must be an RFC 3339 time such as 2027-03-01T00:00:00Z."))
				}
				expiresAt = &t
			}
			c, err := app.gateway(cmd.Context())
			if err != nil {
				return err
			}
			a, err := findApplication(cmd.Context(), c, args[0])
			if err != nil {
				return err
			}
			in := gen.CredentialCreate{PrincipalType: "application", PrincipalID: a.ID, Scopes: scopes(scopeFlags), ExpiresAt: expiresAt}
			if !cmd.Flags().Changed("scope") {
				in.Scopes = a.Capabilities
			}
			if app.Globals.DryRun {
				app.Out.Infof("Dry run: no credential was issued.")
				return app.Out.Result(in, func(w io.Writer) error {
					_, err := fmt.Fprintf(w, "Would issue a credential for %s with scopes %s.\n", a.Name, joinScopes(in.Scopes))
					return err
				})
			}
			var out gen.IssuedCredential
			if err := c.Do(cmd.Context(), http.MethodPost, "/v1/credentials", in, &out); err != nil {
				return err
			}
			app.Out.Warnf("Store this secret now, e.g. in your password manager or secret store: it is shown only once.")
			return app.Out.Result(out, func(w io.Writer) error {
				_, err := fmt.Fprintf(w, "Issued credential %s (prefix %s) for %s, scopes %s%s.\n\n%s\n",
					out.Credential.ID, out.Credential.Prefix, a.Name, joinScopes(out.Credential.Scopes), expiry(out.Credential.ExpiresAt), out.Secret)
				return err
			})
		},
	}
	cmd.Flags().StringSliceVar(&scopeFlags, "scope", nil, "a scope it holds, within the application's capabilities (repeat, or separate with commas)")
	cmd.Flags().StringVar(&expires, "expires-at", "", "when it expires, RFC 3339")
	return gatewayCmd(cmd)
}

func expiry(t *time.Time) string {
	if t == nil {
		return ", no expiry"
	}
	return ", expires " + t.Format(time.RFC3339)
}

func newKeysListCmd(app *App) *cobra.Command {
	var limit int
	var cursor string
	cmd := &cobra.Command{
		Use:   "list <application> [--limit N] [--cursor C]",
		Short: "List an application's credentials (never their secrets)",
		Args:  oneArg("an application ID or name"),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := app.gateway(cmd.Context())
			if err != nil {
				return err
			}
			a, err := findApplication(cmd.Context(), c, args[0])
			if err != nil {
				return err
			}
			q := pageQuery(url.Values{"principalType": {"application"}, "principalId": {a.ID}}, limit, cursor)
			var out gen.CredentialList
			if err := c.Do(cmd.Context(), http.MethodGet, withQuery("/v1/credentials", q), nil, &out); err != nil {
				return err
			}
			return app.Out.Result(out, credentialsHuman(out))
		},
	}
	listFlags(cmd, &limit, &cursor)
	return gatewayCmd(cmd)
}

func credentialsHuman(out gen.CredentialList) func(io.Writer) error {
	return func(w io.Writer) error {
		if len(out.Items) == 0 {
			_, err := io.WriteString(w, "No credentials.\n")
			return err
		}
		tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
		_, _ = fmt.Fprintln(tw, "ID\tPREFIX\tSCOPES\tEXPIRES\tSTATE")
		for _, c := range out.Items {
			exp := "-"
			if c.ExpiresAt != nil {
				exp = c.ExpiresAt.Format(time.RFC3339)
			}
			state := "active"
			switch {
			case c.RevokedAt != nil:
				state = "revoked"
			case c.ExpiresAt != nil && c.ExpiresAt.Before(time.Now()):
				state = "expired"
			}
			_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", c.ID, c.Prefix, joinScopes(c.Scopes), exp, state)
		}
		if err := tw.Flush(); err != nil {
			return err
		}
		return nextPage(w, out.NextCursor)
	}
}

func newKeysRevokeCmd(app *App) *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "revoke <credential ID> [--yes]",
		Short: "Revoke a credential; requests with it fail from the next one",
		Long: "Asks for confirmation, or needs --yes when it can't ask (--non-interactive, --json, no\n" +
			"terminal). When the revocation needs an operator's approval, nothing is revoked yet: it\n" +
			"prints the pending approval request and exits 5. --yes never satisfies an approval.",
		Args: oneArg("a credential ID"),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := args[0]
			if !uuidPattern.MatchString(id) {
				return errs.New(gen.ErrUsageInvalid, errs.WithMessage("%q is not a credential ID.", id),
					errs.WithHint("Credential IDs are UUIDs; `starpath apps keys list <application>` shows them."))
			}
			if app.Globals.DryRun {
				app.Out.Infof("Dry run: credential %s was not revoked.", id)
				return app.Out.Result(map[string]string{"credentialId": id}, func(w io.Writer) error {
					_, err := fmt.Fprintf(w, "Would revoke credential %s.\n", id)
					return err
				})
			}
			if !yes {
				if !app.CanPrompt() {
					return errs.New(gen.ErrUsageInvalid,
						errs.WithMessage("Revoking a credential needs confirmation."),
						errs.WithHint("Add --yes to confirm, or run it in a terminal without --non-interactive."))
				}
				if !app.confirmYes(fmt.Sprintf("Revoke credential %s? Requests with it fail from the next one. [y/N] ", id)) {
					return errs.New(gen.ErrInterrupted, errs.WithMessage("Cancelled: nothing was revoked."))
				}
			}
			c, err := app.gateway(cmd.Context())
			if err != nil {
				return err
			}
			var out gen.Credential
			if err := c.Do(cmd.Context(), http.MethodPost, "/v1/credentials/"+url.PathEscape(id)+"/revoke", nil, &out); err != nil {
				return err
			}
			return app.Out.Result(out, func(w io.Writer) error {
				_, err := fmt.Fprintf(w, "Revoked credential %s (prefix %s).\n", out.ID, out.Prefix)
				return err
			})
		},
	}
	cmd.Flags().BoolVar(&yes, "yes", false, "revoke without asking")
	return gatewayCmd(cmd)
}

// confirmYes asks a yes/no question on the terminal; only y or yes confirms.
func (a *App) confirmYes(question string) bool {
	_, _ = io.WriteString(a.Env.Stderr, question)
	line, _ := bufio.NewReader(a.Env.Stdin).ReadString('\n')
	answer := strings.ToLower(strings.TrimSpace(line))
	return answer == "y" || answer == "yes"
}

// ---------- agents ----------

func newAgentsCmd(app *App) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "agents",
		Short: "Register agents, manage their permissions and read the audit trail",
		Long: "An agent acts for an application (or for the operator), with scopes within its owner's\n" +
			"capabilities and an approval policy: the actions it may only request. Issue an agent's\n" +
			"credential with the REST API or the console.",
		Args: noArgs,
	}
	cmd.AddCommand(newAgentsRegisterCmd(app), newAgentsListCmd(app), newAgentsPermissionsCmd(app), newAgentsAuditCmd(app))
	return cmd
}

func policy(actions []string) *gen.ApprovalPolicy {
	p := &gen.ApprovalPolicy{Require: []gen.Action{}}
	for _, a := range actions {
		if a = strings.TrimSpace(a); a != "" {
			p.Require = append(p.Require, gen.Action(a))
		}
	}
	return p
}

func newAgentsRegisterCmd(app *App) *cobra.Command {
	var owner string
	var scopeFlags, require []string
	cmd := &cobra.Command{
		Use:   "register <name> [--app <application>] [--scope <scope>]... [--require <action>]...",
		Short: "Register an agent for an application",
		Long: "--app is its owner application (ID or name); an application's own credential registers\n" +
			"agents for itself, and an operator without --app registers an operator agent. --require\n" +
			"lists actions the agent may only request, never run (e.g. credentials.revoke).",
		Args: oneArg("an agent name"),
		RunE: func(cmd *cobra.Command, args []string) error {
			in := gen.AgentCreate{Name: args[0], Scopes: scopes(scopeFlags)}
			if cmd.Flags().Changed("require") {
				in.ApprovalPolicy = policy(require)
			}
			c, err := app.gateway(cmd.Context())
			if err != nil {
				return err
			}
			if owner != "" {
				a, err := findApplication(cmd.Context(), c, owner)
				if err != nil {
					return err
				}
				in.OwnerApplicationID = &a.ID
			}
			if app.Globals.DryRun {
				app.Out.Infof("Dry run: agent %q was not registered.", in.Name)
				return app.Out.Result(in, func(w io.Writer) error {
					_, err := fmt.Fprintf(w, "Would register agent %s with scopes %s.\n", in.Name, joinScopes(in.Scopes))
					return err
				})
			}
			var out gen.Agent
			if err := c.Do(cmd.Context(), http.MethodPost, "/v1/agents", in, &out); err != nil {
				return err
			}
			return app.Out.Result(out, agentHuman(out, "Registered"))
		},
	}
	cmd.Flags().StringVar(&owner, "app", "", "the owner application, ID or name")
	cmd.Flags().StringSliceVar(&scopeFlags, "scope", nil, "a scope it holds (repeat, or separate with commas)")
	cmd.Flags().StringSliceVar(&require, "require", nil, "an action it may only request (repeat, or separate with commas)")
	return gatewayCmd(cmd)
}

// needsApproval is the actions an approval policy lists, or "-".
func needsApproval(p gen.ApprovalPolicy) string {
	if len(p.Require) == 0 {
		return "-"
	}
	require := make([]string, len(p.Require))
	for i, r := range p.Require {
		require[i] = string(r)
	}
	return strings.Join(require, ",")
}

func agentHuman(a gen.Agent, verb string) func(io.Writer) error {
	return func(w io.Writer) error {
		owner := "operator"
		if a.OwnerApplicationID != nil {
			owner = "application " + *a.OwnerApplicationID
		}
		needs := needsApproval(a.ApprovalPolicy)
		tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
		if verb != "" {
			_, _ = fmt.Fprintf(tw, "%s agent %s.\n", verb, display(a.Name))
		}
		_, _ = fmt.Fprintf(tw, "ID\t%s\nName\t%s\nOwner\t%s\nScopes\t%s\nNeeds approval\t%s\nCreated\t%s\n",
			a.ID, display(a.Name), owner, joinScopes(a.Scopes), needs, a.CreatedAt.Format(time.RFC3339))
		return tw.Flush()
	}
}

func newAgentsListCmd(app *App) *cobra.Command {
	var limit int
	var cursor string
	cmd := &cobra.Command{
		Use:   "list [--limit N] [--cursor C]",
		Short: "List the agents you may see",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := app.gateway(cmd.Context())
			if err != nil {
				return err
			}
			var out gen.AgentList
			if err := c.Do(cmd.Context(), http.MethodGet, withQuery("/v1/agents", pageQuery(url.Values{}, limit, cursor)), nil, &out); err != nil {
				return err
			}
			return app.Out.Result(out, func(w io.Writer) error {
				if len(out.Items) == 0 {
					_, err := io.WriteString(w, "No agents. Register one with `starpath agents register <name>`.\n")
					return err
				}
				tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
				_, _ = fmt.Fprintln(tw, "NAME\tID\tOWNER\tSCOPES\tNEEDS APPROVAL")
				for _, a := range out.Items {
					owner := "operator"
					if a.OwnerApplicationID != nil {
						owner = *a.OwnerApplicationID
					}
					_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", display(a.Name), a.ID, owner, joinScopes(a.Scopes), needsApproval(a.ApprovalPolicy))
				}
				if err := tw.Flush(); err != nil {
					return err
				}
				return nextPage(w, out.NextCursor)
			})
		},
	}
	listFlags(cmd, &limit, &cursor)
	return gatewayCmd(cmd)
}

func newAgentsPermissionsCmd(app *App) *cobra.Command {
	var scopeFlags, require []string
	cmd := &cobra.Command{
		Use:   "permissions <agent> [--set-scopes <scopes>] [--require <actions>]",
		Short: "Show an agent's scopes and approval policy, or change them",
		Long: "Without flags it shows them. --set-scopes replaces its scopes (within its owner's\n" +
			"capabilities); --require replaces the actions it may only request (an empty value clears\n" +
			"them; agents can't change policies). Changes apply from its next request. <agent> is an ID\n" +
			"or an unambiguous name.",
		Args: oneArg("an agent ID or name"),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := app.gateway(cmd.Context())
			if err != nil {
				return err
			}
			a, err := findAgent(cmd.Context(), c, args[0])
			if err != nil {
				return err
			}
			patch := map[string]any{}
			proposed := a
			if cmd.Flags().Changed("set-scopes") {
				proposed.Scopes = scopes(scopeFlags)
				patch["scopes"] = proposed.Scopes
			}
			if cmd.Flags().Changed("require") {
				p := policy(require)
				proposed.ApprovalPolicy = *p
				patch["approvalPolicy"] = p
			}
			if len(patch) == 0 {
				return app.Out.Result(a, agentHuman(a, ""))
			}
			if app.Globals.DryRun {
				// --json prints the change that would be sent; the table shows the result.
				app.Out.Infof("Dry run: agent %q was not changed.", a.Name)
				return app.Out.Result(patch, agentHuman(proposed, "Would change"))
			}
			var out gen.Agent
			if err := c.Do(cmd.Context(), http.MethodPatch, "/v1/agents/"+url.PathEscape(a.ID), patch, &out); err != nil {
				return err
			}
			return app.Out.Result(out, agentHuman(out, "Changed"))
		},
	}
	cmd.Flags().StringSliceVar(&scopeFlags, "set-scopes", nil, "the agent's new scopes, separated with commas")
	cmd.Flags().StringSliceVar(&require, "require", nil, "the actions it may only request, separated with commas")
	return gatewayCmd(cmd)
}

func newAgentsAuditCmd(app *App) *cobra.Command {
	var actor, action, since, until, cursor string
	var limit int
	cmd := &cobra.Command{
		Use:   "audit [--actor <id>] [--action <action>] [--since <time>] [--until <time>]",
		Short: "Search the audit trail, newest first",
		Long: "--actor is a principal ID, --action an action such as credentials.revoke, and --since and\n" +
			"--until RFC 3339 times or durations before now (e.g. 24h). Applications and their agents\n" +
			"see only their own application's records.",
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			q := pageQuery(url.Values{}, limit, cursor)
			if actor != "" {
				q.Set("actor", actor)
			}
			if action != "" {
				q.Set("action", action)
			}
			for name, v := range map[string]string{"since": since, "until": until} {
				if v == "" {
					continue
				}
				t, err := timeOrAgo(v, time.Now())
				if err != nil {
					return errs.New(gen.ErrUsageInvalid, errs.WithMessage("--%s must be an RFC 3339 time or a duration such as 24h.", name))
				}
				q.Set(name, t.UTC().Format(time.RFC3339))
			}
			c, err := app.gateway(cmd.Context())
			if err != nil {
				return err
			}
			var out gen.AuditRecordList
			if err := c.Do(cmd.Context(), http.MethodGet, withQuery("/v1/audit", q), nil, &out); err != nil {
				return err
			}
			return app.Out.Result(out, func(w io.Writer) error {
				if len(out.Items) == 0 {
					_, err := io.WriteString(w, "No matching audit records.\n")
					return err
				}
				tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
				_, _ = fmt.Fprintln(tw, "AT\tACTOR\tACTION\tRESULT\tTARGET\tINTERFACE")
				for _, r := range out.Items {
					target := "-"
					if r.Target != nil {
						target = *r.Target
					}
					_, _ = fmt.Fprintf(tw, "%s\t%s %s\t%s\t%s\t%s\t%s\n", r.At.Format(time.RFC3339), r.PrincipalType, r.PrincipalID,
						r.Action, r.Result, target, r.Interface)
				}
				if err := tw.Flush(); err != nil {
					return err
				}
				return nextPage(w, out.NextCursor)
			})
		},
	}
	cmd.Flags().StringVar(&actor, "actor", "", "principal ID of the actor")
	cmd.Flags().StringVar(&action, "action", "", "action name, e.g. credentials.revoke")
	cmd.Flags().StringVar(&since, "since", "", "from this time (RFC 3339) or this long ago (e.g. 24h)")
	cmd.Flags().StringVar(&until, "until", "", "up to this time (RFC 3339) or this long ago")
	listFlags(cmd, &limit, &cursor)
	return gatewayCmd(cmd)
}

// timeOrAgo parses an RFC 3339 time, or a duration before now.
func timeOrAgo(v string, now time.Time) (time.Time, error) {
	if t, err := time.Parse(time.RFC3339, v); err == nil {
		return t, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil || d < 0 {
		return time.Time{}, fmt.Errorf("not a time or duration")
	}
	return now.Add(-d), nil
}
