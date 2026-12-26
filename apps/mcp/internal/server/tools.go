package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strconv"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Bankole2000/starpath/apps/mcp/internal/gateway"
	"github.com/Bankole2000/starpath/packages/contracts"
	"github.com/Bankole2000/starpath/packages/contracts/gen"
	"github.com/Bankole2000/starpath/packages/core/errs"
	"github.com/Bankole2000/starpath/packages/core/log"
)

// caller makes the gateway calls of one MCP request, as its caller.
type caller struct {
	gw        *gateway.Client
	cred      string
	requestID string
	log       *slog.Logger
}

func (c caller) ctx(ctx context.Context) context.Context { return log.WithRequestID(ctx, c.requestID) }

// tool is the handler of a manifest tool: it checks the arguments against the tool's input
// schema, calls the gateway, and returns the result as structured content (checked against
// the output schema), or isError with the error body as structured content.
func (c caller) tool(name string) mcp.ToolHandler {
	return func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		ctx = c.ctx(ctx)
		raw := json.RawMessage(`{}`)
		if req.Params != nil && len(req.Params.Arguments) > 0 {
			raw = req.Params.Arguments
		}
		var args map[string]any
		if err := json.Unmarshal(raw, &args); err != nil {
			return errorResult(errs.New(gen.ErrValidationFailed, errs.WithMessage("The arguments are not a JSON object."))), nil
		}
		if err := contracts.ValidateToolInput(name, args); err != nil {
			return errorResult(validationError(err)), nil
		}
		out, err := c.call(ctx, name, args)
		if err != nil {
			return errorResult(err), nil
		}
		if err := contracts.ValidateToolOutput(name, out); err != nil {
			// The gateway answered something its contract doesn't allow: report it, never
			// pass on a result that breaks the tool's schema.
			c.log.ErrorContext(ctx, "a tool result breaks its schema", slog.String("tool", name), slog.String("error", err.Error()))
			return errorResult(errs.New(gen.ErrInternal, errs.WithMessage("The gateway's answer to %s doesn't match the tool's schema.", name))), nil
		}
		text, err := json.Marshal(out)
		if err != nil {
			return errorResult(errs.Wrap(gen.ErrInternal, err)), nil
		}
		return &mcp.CallToolResult{StructuredContent: out, Content: []mcp.Content{&mcp.TextContent{Text: string(text)}}}, nil
	}
}

// call runs one tool against the gateway and returns its structured result.
func (c caller) call(ctx context.Context, name string, args map[string]any) (any, error) {
	switch name {
	case "whoami":
		return c.get(ctx, "/v1/whoami", nil)
	case "get_health":
		return c.get(ctx, "/v1/health", nil)
	case "search_audit":
		q := url.Values{}
		for _, k := range []string{"actor", "action", "since", "until", "cursor"} {
			if v, ok := args[k].(string); ok {
				q.Set(k, v)
			}
		}
		if v, ok := args["limit"].(float64); ok {
			q.Set("limit", strconv.FormatInt(int64(v), 10))
		}
		return c.get(ctx, "/v1/audit", q)
	case "revoke_credential":
		id, _ := args["credentialId"].(string)
		a, err := c.gw.Do(ctx, c.cred, http.MethodPost, "/v1/credentials/"+url.PathEscape(id)+"/revoke", nil, nil)
		if err != nil {
			return nil, err
		}
		switch a.Status {
		case http.StatusOK:
			return wrap("credential", a.Body)
		case http.StatusAccepted: // it needs an operator's approval: nothing was revoked
			return wrap("approvalRequest", a.Body)
		}
		return nil, gateway.ErrorOf(a)
	case "get_approval":
		id, _ := args["approvalId"].(string)
		return c.get(ctx, "/v1/approvals/"+url.PathEscape(id), nil)
	}
	return nil, errs.New(gen.ErrInternal, errs.WithMessage("The tool %s has no implementation.", name))
}

// get calls a GET endpoint and decodes its 200 answer.
func (c caller) get(ctx context.Context, path string, q url.Values) (any, error) {
	a, err := c.gw.Do(ctx, c.cred, http.MethodGet, path, q, nil)
	if err != nil {
		return nil, err
	}
	if a.Status != http.StatusOK {
		return nil, gateway.ErrorOf(a)
	}
	return decode(a.Body)
}

func wrap(key string, body []byte) (any, error) {
	v, err := decode(body)
	if err != nil {
		return nil, err
	}
	return map[string]any{key: v}, nil
}

func decode(body []byte) (any, error) {
	var v any
	if err := json.Unmarshal(body, &v); err != nil {
		return nil, errs.Wrap(gen.ErrInternal, err, errs.WithMessage("The gateway's answer is not JSON."))
	}
	return v, nil
}

// errorResult is a failed tool call: isError, with the error body (error.v1.json) as
// structured content and as text.
func errorResult(err error) *mcp.CallToolResult {
	body := errs.Body(err)
	text, _ := json.Marshal(body)
	return &mcp.CallToolResult{IsError: true, StructuredContent: body, Content: []mcp.Content{&mcp.TextContent{Text: string(text)}}}
}

// validationError is VALIDATION_FAILED listing every problem of a schema check.
func validationError(err error) error {
	var verr *contracts.ValidationError
	if !errors.As(err, &verr) {
		return errs.New(gen.ErrValidationFailed)
	}
	problems := make([]map[string]string, 0, len(verr.Problems))
	for _, p := range verr.Problems {
		path := p.Path
		if path == "" {
			path = "/"
		}
		problems = append(problems, map[string]string{"path": path, "message": p.Message})
	}
	return errs.New(gen.ErrValidationFailed, errs.WithDetail("problems", problems))
}

// resource reads a manifest resource from the gateway.
func (c caller) resource(uri, mimeType string) mcp.ResourceHandler {
	return func(ctx context.Context, _ *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		ctx = c.ctx(ctx)
		path := map[string]string{"starpath://status": "/v1/health", "starpath://openapi/gateway.v1": "/v1/openapi.yaml"}[uri]
		if path == "" {
			return nil, mcp.ResourceNotFoundError(uri)
		}
		a, err := c.gw.Do(ctx, c.cred, http.MethodGet, path, nil, nil)
		if err != nil {
			return nil, err
		}
		if a.Status != http.StatusOK {
			return nil, gateway.ErrorOf(a)
		}
		return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{{URI: uri, MIMEType: mimeType, Text: string(a.Body)}}}, nil
	}
}

var serviceName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)

// diagnosePrompt is diagnose_deployment: it only guides the model through reading the
// deployment's health (and, with audit:read, its recent audit records) and suggesting the
// commands an operator should run. It changes nothing and calls no tool itself.
func diagnosePrompt(canReadAudit bool) mcp.PromptHandler {
	return func(_ context.Context, req *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
		focus := ""
		if req.Params != nil {
			if svc := req.Params.Arguments["service"]; svc != "" {
				if !serviceName.MatchString(svc) {
					return nil, fmt.Errorf("service must be a service name such as postgres")
				}
				focus = " Focus on the " + svc + " service."
			}
		}
		steps := "1. Call get_health. List every service that isn't healthy and every check that isn't ok, with its detail.\n"
		if canReadAudit {
			steps += "2. Call search_audit for the last day's records, and note refused or failed actions that could explain the problem.\n"
		} else {
			steps += "2. You can't read the audit trail (it needs audit:read); say so if it would have helped.\n"
		}
		steps += "3. Suggest the starpath commands an operator should run next, such as `starpath status`, " +
			"`starpath logs <service>`, `starpath doctor` or `starpath up`, and say what each would show or fix.\n"
		text := "Diagnose why this Starpath deployment is unhealthy." + focus + "\n\n" + steps +
			"\nOnly read: don't call any tool that changes something."
		return &mcp.GetPromptResult{
			Description: "Diagnose the deployment",
			Messages:    []*mcp.PromptMessage{{Role: "user", Content: &mcp.TextContent{Text: text}}},
		}, nil
	}
}
