package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/spf13/cobra"

	"github.com/Bankole2000/starpath/apps/cli/internal/remote"
	"github.com/Bankole2000/starpath/packages/contracts/gen"
	"github.com/Bankole2000/starpath/packages/core/errs"
)

// The mcp commands (TASK-025; docs/ROADMAP.md, M2 wave contract, MCP): `mcp serve` is a
// stdio MCP server for local clients that relays to the gateway's /mcp with the profile's
// credential; `config` prints client configuration; `tools list`, `tools describe` and
// `test` connect to /mcp the same way. What a client sees is what the mcp service lists to
// the credential, so its scopes decide (the relay adds and removes nothing).

// httpPlaceholder stands for the agent credential in printed client configuration; the
// CLI never prints a credential.
const httpPlaceholder = "Bearer <agent credential>"

func newMCPCmd(app *App) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "mcp",
		Short: "Connect MCP clients (coding agents) to Starpath",
		Long: "Starpath's MCP server offers tools, resources and prompts within the caller's scopes.\n" +
			"Remote clients connect over Streamable HTTP to the gateway's /mcp with an agent\n" +
			"credential; local clients run `starpath mcp serve`, which relays over stdio with the\n" +
			"profile's credential.",
		Args: noArgs,
	}
	tools := &cobra.Command{
		Use:   "tools",
		Short: "List and describe the MCP tools the profile's credential may use",
		Args:  noArgs,
	}
	tools.AddCommand(newMCPToolsListCmd(app), newMCPToolsDescribeCmd(app))
	cmd.AddCommand(newMCPServeCmd(app), newMCPConfigCmd(app), tools, newMCPTestCmd(app))
	return cmd
}

// gatewayTarget is the target, its client and the version check (App.gateway).
func (a *App) gatewayTarget(ctx context.Context) (remote.Target, *remote.Client, error) {
	t, err := a.target()
	if err != nil {
		return t, nil, err
	}
	a.Out.Debugf("Using %s (%s).", t.Profile, t.URL)
	c := t.Client(a.Env.Build.Version)
	a.checkVersion(ctx, c)
	return t, c, nil
}

func mcpEndpoint(base string) string { return strings.TrimRight(base, "/") + "/mcp" }

// mcpAuth adds the credential and the CLI's headers to every MCP request.
type mcpAuth struct {
	credential, version string
	base                http.RoundTripper
}

func (t mcpAuth) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+t.credential)
	r.Header.Set("X-Starpath-Interface", "mcp")
	r.Header.Set("User-Agent", "starpath-cli/"+orDev(t.version))
	return t.base.RoundTrip(r)
}

func orDev(v string) string {
	if v == "" {
		return "dev"
	}
	return v
}

// connectMCP checks the credential (GET /v1/whoami, so a bad one is AUTH_UNAUTHENTICATED and
// an unreachable gateway exit 4, as for every gateway command), then opens an MCP session
// on /mcp. Redirects are never followed, as in remote.Client.
func connectMCP(ctx context.Context, c *remote.Client) (*mcp.ClientSession, error) {
	if _, err := c.Whoami(ctx); err != nil {
		return nil, err
	}
	base := http.DefaultTransport
	if c.HTTP != nil && c.HTTP.Transport != nil {
		base = c.HTTP.Transport
	}
	httpClient := &http.Client{
		Transport:     mcpAuth{credential: c.Credential, version: c.Version, base: base},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "starpath-cli", Version: orDev(c.Version)}, nil)
	endpoint := mcpEndpoint(c.BaseURL)
	cs, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: endpoint, HTTPClient: httpClient, DisableStandaloneSSE: true}, nil)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, errs.From(ctxErr)
		}
		return nil, errs.Wrap(gen.ErrDependencyUnavailable, err,
			errs.WithMessage("Couldn't open an MCP session at %s.", endpoint),
			errs.WithHint("The gateway accepted the credential, so the cause below is from /mcp: check that the deployment's mcp service is running (`starpath status` on its host)."),
			errs.WithDetail("url", endpoint),
			errs.WithDetail("cause", err.Error()))
	}
	return cs, nil
}

// withDefaultTimeout bounds a short command (not serve) when --timeout isn't given.
func withDefaultTimeout(ctx context.Context) (context.Context, context.CancelFunc) {
	if _, ok := ctx.Deadline(); ok {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, remote.DefaultRequestTimeout)
}

// mcpError is the error for a failed MCP request: the command's timeout or cancellation
// (TIMEOUT, exit 6; INTERRUPTED, exit 130) when that is why it failed, otherwise
// DEPENDENCY_UNAVAILABLE.
func mcpError(ctx context.Context, err error, what string) error {
	var e *errs.Error
	if errors.As(err, &e) {
		return e
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return errs.From(ctxErr)
	}
	return errs.Wrap(gen.ErrDependencyUnavailable, err,
		errs.WithMessage("The MCP server failed to %s.", what),
		errs.WithDetail("cause", err.Error()))
}

func listTools(ctx context.Context, cs *mcp.ClientSession) ([]*mcp.Tool, error) {
	var out []*mcp.Tool
	params := &mcp.ListToolsParams{}
	for {
		res, err := cs.ListTools(ctx, params)
		if err != nil {
			return nil, mcpError(ctx, err, "list its tools")
		}
		out = append(out, res.Tools...)
		if res.NextCursor == "" {
			return out, nil
		}
		params.Cursor = res.NextCursor
	}
}

func listResources(ctx context.Context, cs *mcp.ClientSession) ([]*mcp.Resource, error) {
	var out []*mcp.Resource
	params := &mcp.ListResourcesParams{}
	for {
		res, err := cs.ListResources(ctx, params)
		if err != nil {
			return nil, mcpError(ctx, err, "list its resources")
		}
		out = append(out, res.Resources...)
		if res.NextCursor == "" {
			return out, nil
		}
		params.Cursor = res.NextCursor
	}
}

func listPrompts(ctx context.Context, cs *mcp.ClientSession) ([]*mcp.Prompt, error) {
	var out []*mcp.Prompt
	params := &mcp.ListPromptsParams{}
	for {
		res, err := cs.ListPrompts(ctx, params)
		if err != nil {
			return nil, mcpError(ctx, err, "list its prompts")
		}
		out = append(out, res.Prompts...)
		if res.NextCursor == "" {
			return out, nil
		}
		params.Cursor = res.NextCursor
	}
}

// ---------- serve ----------

type nopWriteCloser struct{ io.Writer }

func (nopWriteCloser) Close() error { return nil }

func newMCPServeCmd(app *App) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "serve",
		Short: "Run a stdio MCP server that relays to the gateway's /mcp with the profile's credential",
		Long: "For local MCP clients: configure the client to run `starpath mcp serve --profile <name>`\n" +
			"(`starpath mcp config` prints the configuration). It speaks MCP on stdin and stdout and\n" +
			"diagnostics go to stderr. It lists the tools, resources and prompts the gateway lists to\n" +
			"the profile's credential when it starts; restart it after changing the credential's\n" +
			"scopes. Every call is made with that credential, so the gateway's permissions and\n" +
			"approvals apply.",
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			t, c, err := app.gatewayTarget(ctx)
			if err != nil {
				return err
			}
			cs, err := connectMCP(ctx, c)
			if err != nil {
				return err
			}
			defer func() { _ = cs.Close() }()
			srv, n, err := relayServer(ctx, cs, app.logger())
			if err != nil {
				return err
			}
			app.Out.Infof("Serving MCP on stdio for %s (%s): %d tools, %d resources, %d prompts.", t.Profile, mcpEndpoint(t.URL), n[0], n[1], n[2])
			err = srv.Run(ctx, &mcp.IOTransport{Reader: io.NopCloser(app.Env.Stdin), Writer: nopWriteCloser{app.Env.Stdout}})
			if err == nil || errors.Is(err, io.EOF) || errors.Is(err, mcp.ErrConnectionClosed) || ctx.Err() == nil && isClosed(err) {
				return nil
			}
			return err
		},
	}
	return gatewayCmd(cmd)
}

// isClosed reports the errors a stdio session ends with when the client closes its end.
func isClosed(err error) bool {
	return errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.ErrClosedPipe) || errors.Is(err, os.ErrClosed)
}

func (a *App) logger() *slog.Logger {
	if !a.Globals.Verbose {
		return slog.New(slog.DiscardHandler)
	}
	return slog.New(slog.NewTextHandler(a.Env.Stderr, &slog.HandlerOptions{Level: slog.LevelDebug}))
}

// relayServer is a local MCP server with the remote session's tools, resources and prompts;
// each call, read and get is sent to the remote session and its answer returned unchanged.
// n counts the tools, resources and prompts.
func relayServer(ctx context.Context, cs *mcp.ClientSession, log *slog.Logger) (*mcp.Server, [3]int, error) {
	var n [3]int
	tools, err := listTools(ctx, cs)
	if err != nil {
		return nil, n, err
	}
	resources, err := listResources(ctx, cs)
	if err != nil {
		return nil, n, err
	}
	prompts, err := listPrompts(ctx, cs)
	if err != nil {
		return nil, n, err
	}
	n = [3]int{len(tools), len(resources), len(prompts)}
	impl := &mcp.Implementation{Name: "starpath", Version: "unknown"}
	var instructions string
	if init := cs.InitializeResult(); init != nil {
		if init.ServerInfo != nil {
			impl = init.ServerInfo
		}
		instructions = init.Instructions
	}
	srv := mcp.NewServer(impl, &mcp.ServerOptions{
		Logger:       log,
		Instructions: instructions,
		Capabilities: &mcp.ServerCapabilities{Tools: &mcp.ToolCapabilities{}, Resources: &mcp.ResourceCapabilities{}, Prompts: &mcp.PromptCapabilities{}},
	})
	for _, t := range tools {
		srv.AddTool(t, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			params := &mcp.CallToolParams{Meta: req.Params.Meta, Name: req.Params.Name}
			if len(req.Params.Arguments) > 0 {
				params.Arguments = req.Params.Arguments
			}
			return cs.CallTool(ctx, params)
		})
	}
	for _, r := range resources {
		srv.AddResource(r, func(ctx context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
			return cs.ReadResource(ctx, &mcp.ReadResourceParams{Meta: req.Params.Meta, URI: req.Params.URI})
		})
	}
	for _, p := range prompts {
		srv.AddPrompt(p, func(ctx context.Context, req *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
			return cs.GetPrompt(ctx, &mcp.GetPromptParams{Meta: req.Params.Meta, Name: req.Params.Name, Arguments: req.Params.Arguments})
		})
	}
	return srv, n, nil
}

// ---------- config ----------

func newMCPConfigCmd(app *App) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "config",
		Short: "Print MCP client configuration for stdio and Streamable HTTP",
		Long: "Prints how MCP clients connect: locally over stdio through `starpath mcp serve` (with the\n" +
			"profile's stored credential), or remotely over Streamable HTTP at the gateway's /mcp with\n" +
			"an agent credential as a bearer token. It never prints a credential: put the agent's in\n" +
			"place of the placeholder, ideally through the client's secret or environment support.",
		Args: noArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			t, err := app.target()
			if err != nil {
				return err
			}
			args := []string{"mcp", "serve", "--profile", t.Profile}
			if t.Profile == remote.LocalProfile {
				path, err := filepath.Abs(app.configPath())
				if err != nil {
					return errs.Wrap(gen.ErrInternal, err)
				}
				args = []string{"mcp", "serve", "--config", path}
			}
			out := gen.MCPClientConfig{
				Profile: t.Profile,
				Stdio:   gen.MCPClientConfigStdio{Command: "starpath", Args: args},
				StreamableHttp: gen.MCPClientConfigStreamableHttp{
					URL:     mcpEndpoint(t.URL),
					Headers: gen.MCPClientConfigStreamableHttpHeaders{Authorization: httpPlaceholder},
				},
			}
			return app.Out.Result(out, func(w io.Writer) error {
				stdio := map[string]any{"mcpServers": map[string]any{"starpath": map[string]any{"command": out.Stdio.Command, "args": out.Stdio.Args}}}
				httpCfg := map[string]any{"mcpServers": map[string]any{"starpath": map[string]any{
					"type": "http", "url": out.StreamableHttp.URL, "headers": map[string]string{"Authorization": httpPlaceholder},
				}}}
				if _, err := fmt.Fprintf(w, "Local clients (stdio, with the credential of %s), in the client's MCP configuration:\n", t.Profile); err != nil {
					return err
				}
				if err := indentJSON(w, stdio); err != nil {
					return err
				}
				if _, err := io.WriteString(w, "\nRemote clients (Streamable HTTP), with an agent credential in place of the placeholder:\n"); err != nil {
					return err
				}
				return indentJSON(w, httpCfg)
			})
		},
	}
	return gatewayCmd(cmd)
}

// indentJSON prints v as indented JSON, without escaping <, > and & (it is for people).
func indentJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

// ---------- tools ----------

// toolInfo is the contract form of a listed tool (mcp-tool.v1.json).
func toolInfo(t *mcp.Tool) (gen.MCPToolInfo, error) {
	var info gen.MCPToolInfo
	raw, err := json.Marshal(t)
	if err == nil {
		err = json.Unmarshal(raw, &info)
	}
	if err != nil {
		return info, errs.Wrap(gen.ErrInternal, err, errs.WithMessage("The MCP server listed a tool this CLI can't read."))
	}
	return info, nil
}

// sessionTools connects and lists the tools, for the tools and test commands.
func (a *App) sessionTools(ctx context.Context) (*mcp.ClientSession, []*mcp.Tool, error) {
	_, c, err := a.gatewayTarget(ctx)
	if err != nil {
		return nil, nil, err
	}
	cs, err := connectMCP(ctx, c)
	if err != nil {
		return nil, nil, err
	}
	tools, err := listTools(ctx, cs)
	if err != nil {
		_ = cs.Close()
		return nil, nil, err
	}
	return cs, tools, nil
}

func newMCPToolsListCmd(app *App) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List the MCP tools the profile's credential may use",
		Long:  "Connects to the gateway's /mcp with the profile's credential: tools its scopes don't allow aren't listed.",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, cancel := withDefaultTimeout(cmd.Context())
			defer cancel()
			cs, tools, err := app.sessionTools(ctx)
			if err != nil {
				return err
			}
			defer func() { _ = cs.Close() }()
			out := gen.MCPToolList{Tools: []gen.MCPToolInfo{}}
			for _, t := range tools {
				info, err := toolInfo(t)
				if err != nil {
					return err
				}
				out.Tools = append(out.Tools, info)
			}
			return app.Out.Result(out, func(w io.Writer) error {
				if len(out.Tools) == 0 {
					_, err := io.WriteString(w, "No tools: the credential's scopes allow none.\n")
					return err
				}
				tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
				_, _ = fmt.Fprintln(tw, "NAME\tTITLE\tHINTS")
				for _, t := range tools {
					_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\n", t.Name, t.Title, hints(t.Annotations))
				}
				return tw.Flush()
			})
		},
	}
	return gatewayCmd(cmd)
}

func hints(a *mcp.ToolAnnotations) string {
	if a == nil {
		return "-"
	}
	var h []string
	if a.ReadOnlyHint {
		h = append(h, "read-only")
	}
	if a.DestructiveHint != nil && *a.DestructiveHint {
		h = append(h, "destructive")
	}
	if a.IdempotentHint {
		h = append(h, "idempotent")
	}
	if len(h) == 0 {
		return "-"
	}
	return strings.Join(h, ",")
}

func newMCPToolsDescribeCmd(app *App) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "describe <tool>",
		Short: "Show an MCP tool's description, hints and input and output schemas",
		Args:  oneArg("a tool name"),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := withDefaultTimeout(cmd.Context())
			defer cancel()
			cs, tools, err := app.sessionTools(ctx)
			if err != nil {
				return err
			}
			defer func() { _ = cs.Close() }()
			for _, t := range tools {
				if t.Name != args[0] {
					continue
				}
				info, err := toolInfo(t)
				if err != nil {
					return err
				}
				return app.Out.Result(info, func(w io.Writer) error {
					tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
					_, _ = fmt.Fprintf(tw, "Name\t%s\nTitle\t%s\nHints\t%s\n", t.Name, t.Title, hints(t.Annotations))
					if err := tw.Flush(); err != nil {
						return err
					}
					if t.Description != "" {
						if _, err := fmt.Fprintf(w, "\n%s\n\n", t.Description); err != nil {
							return err
						}
					}
					if err := jsonBlock(w, "Input schema", info.InputSchema); err != nil {
						return err
					}
					if info.OutputSchema != nil {
						return jsonBlock(w, "Output schema", info.OutputSchema)
					}
					return nil
				})
			}
			return errs.New(gen.ErrNotFound,
				errs.WithMessage("The MCP server lists no tool %q to this credential.", args[0]),
				errs.WithHint("Run `starpath mcp tools list` to see the tools; one the credential's scopes don't allow isn't listed."),
				errs.WithDetail("tool", args[0]))
		},
	}
	return gatewayCmd(cmd)
}

// ---------- test ----------

func newMCPTestCmd(app *App) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "test",
		Short: "Connect to the gateway's /mcp with the profile's credential and call get_health",
		Long: "Checks the MCP path end to end: authenticates, opens a session, lists the tools and calls\n" +
			"get_health (which needs health:read). It succeeds when the call does, and warns when the\n" +
			"deployment reports itself unhealthy (`starpath status` on its host shows why).",
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, cancel := withDefaultTimeout(cmd.Context())
			defer cancel()
			t, c, err := app.gatewayTarget(ctx)
			if err != nil {
				return err
			}
			cs, err := connectMCP(ctx, c)
			if err != nil {
				return err
			}
			defer func() { _ = cs.Close() }()
			tools, err := listTools(ctx, cs)
			if err != nil {
				return err
			}
			out := gen.MCPTestResult{Profile: t.Profile, URL: mcpEndpoint(t.URL), Tools: []string{}}
			if init := cs.InitializeResult(); init != nil {
				out.ProtocolVersion = init.ProtocolVersion
				if init.ServerInfo != nil {
					out.Server = gen.MCPTestResultServer{Name: init.ServerInfo.Name, Version: init.ServerInfo.Version}
				}
			}
			listed := false
			for _, tool := range tools {
				out.Tools = append(out.Tools, tool.Name)
				listed = listed || tool.Name == "get_health"
			}
			if !listed {
				return errs.New(gen.ErrAuthForbidden,
					errs.WithMessage("The MCP server doesn't list get_health to this credential."),
					errs.WithHint("get_health needs the health:read scope; `starpath mcp tools list` shows what the credential may use."),
					errs.WithDetail("tools", out.Tools))
			}
			res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "get_health"})
			if err != nil {
				return mcpError(ctx, err, "run get_health")
			}
			raw, err := json.Marshal(res.StructuredContent)
			if err != nil {
				return errs.Wrap(gen.ErrInternal, err)
			}
			if res.IsError {
				return toolError(raw)
			}
			if err := json.Unmarshal(raw, &out.Health); err != nil {
				return errs.New(gen.ErrInternal, errs.WithMessage("get_health's result isn't what this CLI expects."),
					errs.WithHint("Check that the CLI and the gateway versions are compatible (`starpath version`)."))
			}
			if !out.Health.Healthy {
				app.Out.Warnf("The deployment reports itself unhealthy; `starpath status` on its host shows why.")
			}
			return app.Out.Result(out, func(w io.Writer) error {
				health := "healthy"
				if !out.Health.Healthy {
					health = "unhealthy"
				}
				_, err := fmt.Fprintf(w, "Connected to %s as %s (MCP %s, %s %s).\n%d tools: %s\nget_health: %s, %d services.\n",
					out.URL, out.Profile, out.ProtocolVersion, out.Server.Name, out.Server.Version, len(out.Tools),
					strings.Join(out.Tools, ", "), health, len(out.Health.Services))
				return err
			})
		},
	}
	return gatewayCmd(cmd)
}

// toolError is the error a failed tool call returns (isError, with the error body as
// structured content).
func toolError(raw []byte) error {
	var body gen.ErrorBody
	if err := json.Unmarshal(raw, &body); err != nil || body.Error.Code == "" {
		return errs.New(gen.ErrInternal, errs.WithMessage("The tool call failed without an error body."))
	}
	code := gen.ErrorCode(body.Error.Code)
	if _, known := gen.Errors[code]; !known {
		return errs.New(gen.ErrInternal,
			errs.WithMessage("%s", body.Error.Message),
			errs.WithHint("This CLI doesn't know the server's error code; upgrading it may help."),
			errs.WithDetail("gatewayCode", body.Error.Code))
	}
	opts := []errs.Option{errs.WithMessage("%s", body.Error.Message)}
	if body.Error.Hint != nil {
		opts = append(opts, errs.WithHint(*body.Error.Hint))
	}
	for k, v := range body.Error.Details {
		opts = append(opts, errs.WithDetail(k, v))
	}
	return errs.New(code, opts...)
}
