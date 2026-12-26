// Package remote is the CLI's gateway client and its profiles (docs/TECHNICAL.md,
// Components: cli internal/remote; docs/ROADMAP.md, M2 wave contract, CLI remote mode).
// Requests and responses use the generated contract types (packages/contracts gen), every
// request says it comes from the CLI (X-Starpath-Interface: cli) and carries a request ID,
// and error bodies become the same errors, and so the same exit codes, as local failures.
package remote

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Bankole2000/starpath/packages/contracts/gen"
	"github.com/Bankole2000/starpath/packages/core/errs"
)

// MaxResponseBytes bounds a gateway response the CLI reads (a page of results is far
// smaller).
const MaxResponseBytes = 16 << 20

// DefaultRequestTimeout bounds one request when the command sets no --timeout (its context
// has no deadline).
const DefaultRequestTimeout = 30 * time.Second

// Client calls one gateway with one credential.
type Client struct {
	// BaseURL is the gateway's URL, e.g. http://127.0.0.1:19480 (no trailing slash needed).
	BaseURL string
	// Credential is the bearer credential (sp_…); it is sent only in the Authorization
	// header and never logged.
	Credential string
	// Version is the CLI's version, sent in User-Agent.
	Version string
	// HTTP is the HTTP client; nil means http.DefaultTransport. Redirects are never
	// followed, whatever client is given: a redirected POST would become a GET, and the
	// credential could follow it to plain http.
	HTTP *http.Client
}

// Whoami returns the caller's principal and scopes (GET /v1/whoami).
func (c *Client) Whoami(ctx context.Context) (gen.Whoami, error) {
	var w gen.Whoami
	err := c.Do(ctx, http.MethodGet, "/v1/whoami", nil, &w)
	return w, err
}

// Meta returns the gateway's API version and the oldest CLI it supports (GET /v1/meta,
// which needs no credential).
func (c *Client) Meta(ctx context.Context) (gen.Meta, error) {
	var m gen.Meta
	err := c.Do(ctx, http.MethodGet, "/v1/meta", nil, &m)
	return m, err
}

// Do sends a request with body (JSON, or nil) and decodes a 200 or 201 response into out
// (or ignores it when out is nil). Every other answer is an error:
//   - 202: APPROVAL_REQUIRED (exit 5), with the pending approval request in
//     details.approvalRequest;
//   - an error body: its code (exit codes as in errors.md), message, hint and details; a
//     code this CLI doesn't know is INTERNAL with the gateway's code in details;
//   - no answer: DEPENDENCY_UNAVAILABLE (exit 4), like M1's DATABASE_UNAVAILABLE.
func (c *Client) Do(ctx context.Context, method, path string, body, out any) error {
	target, err := c.url(path)
	if err != nil {
		return err
	}
	var reader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return errs.Wrap(gen.ErrInternal, err)
		}
		reader = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, target, reader)
	if err != nil {
		return errs.Wrap(gen.ErrInternal, err)
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.Credential != "" {
		req.Header.Set("Authorization", "Bearer "+c.Credential)
	}
	req.Header.Set("X-Starpath-Interface", "cli")
	requestID := NewRequestID()
	req.Header.Set("X-Request-ID", requestID)
	req.Header.Set("User-Agent", "starpath-cli/"+orDev(c.Version))

	resp, err := c.httpClient(ctx).Do(req)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return errs.From(ctxErr)
		}
		return errs.Wrap(gen.ErrDependencyUnavailable, err,
			errs.WithMessage("The gateway at %s can't be reached.", c.BaseURL),
			errs.WithHint("Check the profile's URL and that the deployment is running (`starpath status` on its host)."),
			errs.WithDetail("url", c.BaseURL),
			errs.WithDetail("cause", err.Error()))
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, MaxResponseBytes))
	if err != nil {
		return errs.New(gen.ErrDependencyUnavailable, errs.WithMessage("The gateway's answer was cut off."))
	}
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		return errs.New(gen.ErrDependencyUnavailable,
			errs.WithMessage("The gateway at %s answered with a redirect (%d), which the CLI doesn't follow.", c.BaseURL, resp.StatusCode),
			errs.WithHint("Use the URL it redirects to in the profile: `starpath profile add <name> --url <URL> --force`."),
			errs.WithDetail("url", c.BaseURL),
			errs.WithDetail("location", resp.Header.Get("Location")),
			errs.WithDetail("requestId", requestID))
	}
	switch resp.StatusCode {
	case http.StatusOK, http.StatusCreated:
		if out == nil {
			return nil
		}
		if err := json.Unmarshal(raw, out); err != nil {
			return errs.New(gen.ErrInternal,
				errs.WithMessage("The gateway's answer to %s %s isn't what this CLI expects.", method, path),
				errs.WithHint("Check that the CLI and the gateway versions are compatible (`starpath version`)."),
				errs.WithDetail("requestId", requestID))
		}
		return nil
	case http.StatusAccepted:
		var pending gen.ApprovalRequest
		_ = json.Unmarshal(raw, &pending) // best effort: the details hold what the gateway sent
		return errs.New(gen.ErrApprovalRequired,
			errs.WithMessage("The request waits for an operator's approval (%s).", pending.ID),
			errs.WithHint("Nothing ran. An operator approves or declines the request; the action runs once it is approved."),
			errs.WithDetail("approvalRequest", pending))
	}
	return responseError(resp, raw, requestID)
}

// httpClient is c.HTTP (or a default client) that never follows redirects, with
// DefaultRequestTimeout only when ctx has no deadline, so --timeout can extend it.
func (c *Client) httpClient(ctx context.Context) *http.Client {
	hc := &http.Client{}
	if c.HTTP != nil {
		copied := *c.HTTP
		hc = &copied
	}
	hc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	if _, ok := ctx.Deadline(); !ok && hc.Timeout == 0 {
		hc.Timeout = DefaultRequestTimeout
	}
	return hc
}

// responseError turns an error answer into the error its body names.
func responseError(resp *http.Response, raw []byte, requestID string) error {
	var body gen.ErrorBody
	if err := json.Unmarshal(raw, &body); err != nil || body.Error.Code == "" {
		code := gen.ErrInternal
		if resp.StatusCode == http.StatusBadGateway || resp.StatusCode == http.StatusServiceUnavailable ||
			resp.StatusCode == http.StatusGatewayTimeout {
			code = gen.ErrDependencyUnavailable
		}
		return errs.New(code,
			errs.WithMessage("The gateway answered %d without an error body.", resp.StatusCode),
			errs.WithDetail("status", resp.StatusCode), errs.WithDetail("requestId", requestID))
	}
	code := gen.ErrorCode(body.Error.Code)
	if _, known := gen.Errors[code]; !known {
		return errs.New(gen.ErrInternal,
			errs.WithMessage("%s", body.Error.Message),
			errs.WithHint("This CLI doesn't know the gateway's error code; upgrading it may help."),
			errs.WithDetail("gatewayCode", body.Error.Code), errs.WithDetail("requestId", requestID))
	}
	opts := []errs.Option{errs.WithMessage("%s", body.Error.Message)}
	if body.Error.Hint != nil {
		opts = append(opts, errs.WithHint(*body.Error.Hint))
	}
	for k, v := range body.Error.Details {
		opts = append(opts, errs.WithDetail(k, v))
	}
	if code == gen.ErrRateLimited {
		if s, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil {
			opts = append(opts, errs.WithDetail("retryAfterSeconds", s))
		}
	}
	opts = append(opts, errs.WithDetail("requestId", firstNonEmpty(resp.Header.Get("X-Request-ID"), requestID)))
	return errs.New(code, opts...)
}

func (c *Client) url(path string) (string, error) {
	base, err := url.Parse(strings.TrimRight(c.BaseURL, "/"))
	if err != nil || (base.Scheme != "http" && base.Scheme != "https") || base.Host == "" {
		return "", errs.New(gen.ErrConfigInvalid,
			errs.WithMessage("%q is not a gateway URL.", c.BaseURL),
			errs.WithHint("Use http:// or https:// and the gateway's host, e.g. https://starpath.example.com."))
	}
	return base.String() + path, nil
}

// NewRequestID is a request ID for X-Request-ID, so the gateway's logs and the CLI's
// errors can be matched.
func NewRequestID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b) // crypto/rand never fails on supported platforms
	return "req_" + hex.EncodeToString(b)
}

// CheckVersion returns a warning when the gateway says this CLI is older than it
// supports, or "" (development builds are never warned about).
func CheckVersion(cli string, m gen.Meta) string {
	if cli == "" || cli == "dev" {
		return ""
	}
	have, ok1 := semver(cli)
	want, ok2 := semver(m.MinimumCliVersion)
	if !ok1 || !ok2 || !less(have, want) {
		return ""
	}
	return "This CLI (" + cli + ") is older than the gateway supports (" + m.MinimumCliVersion + " or later); upgrade it."
}

func semver(v string) ([3]int, bool) {
	var out [3]int
	v = strings.TrimPrefix(v, "v")
	if i := strings.IndexAny(v, "-+"); i >= 0 {
		v = v[:i]
	}
	parts := strings.Split(v, ".")
	if len(parts) != 3 {
		return out, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return out, false
		}
		out[i] = n
	}
	return out, true
}

func less(a, b [3]int) bool {
	for i := range a {
		if a[i] != b[i] {
			return a[i] < b[i]
		}
	}
	return false
}

func orDev(v string) string {
	if v == "" {
		return "dev"
	}
	return v
}

func firstNonEmpty(s ...string) string {
	for _, v := range s {
		if v != "" {
			return v
		}
	}
	return ""
}
