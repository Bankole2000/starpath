// Package gateway is the mcp service's client of the gateway's REST API
// (openapi/gateway.v1.yaml). Every call carries the caller's own bearer credential and
// X-Starpath-Interface: mcp, so the gateway authorizes and audits it as the caller's; the
// service has no credential of its own (ADR-011).
package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Bankole2000/starpath/packages/contracts/gen"
	"github.com/Bankole2000/starpath/packages/core/errs"
	"github.com/Bankole2000/starpath/packages/core/log"
)

// MaxResponseBytes bounds a gateway answer the service reads.
const MaxResponseBytes = 16 << 20

// Client calls one gateway.
type Client struct {
	BaseURL string
	// HTTP is the HTTP client; it never follows redirects (they are errors).
	HTTP *http.Client
	// Version is the service's version, sent in User-Agent.
	Version string
}

// New returns a client for baseURL whose calls each take at most timeout.
func New(baseURL, version string, timeout time.Duration) *Client {
	return &Client{
		BaseURL: strings.TrimRight(baseURL, "/"),
		Version: version,
		HTTP: &http.Client{
			Timeout:       timeout,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

// Answer is a gateway response: its status and body.
type Answer struct {
	Status int
	Body   []byte
}

// Do sends a request as credential. A transport failure is DEPENDENCY_UNAVAILABLE; every
// HTTP answer, errors included, is returned for the caller to interpret.
func (c *Client) Do(ctx context.Context, credential, method, path string, query url.Values, body any) (Answer, error) {
	target := c.BaseURL + path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return Answer{}, errs.Wrap(gen.ErrInternal, err)
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, target, reader)
	if err != nil {
		return Answer{}, errs.Wrap(gen.ErrInternal, err)
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if credential != "" {
		req.Header.Set("Authorization", "Bearer "+credential)
	}
	req.Header.Set("X-Starpath-Interface", "mcp")
	if id := log.RequestID(ctx); id != "" {
		req.Header.Set("X-Request-ID", id)
	}
	ua := "starpath-mcp/" + c.Version
	if c.Version == "" {
		ua = "starpath-mcp/dev"
	}
	req.Header.Set("User-Agent", ua)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return Answer{}, errs.From(ctxErr)
		}
		return Answer{}, errs.Wrap(gen.ErrDependencyUnavailable, err, errs.WithMessage("The gateway doesn't answer."))
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, MaxResponseBytes))
	if err != nil {
		return Answer{}, errs.Wrap(gen.ErrDependencyUnavailable, err, errs.WithMessage("The gateway's answer was cut off."))
	}
	return Answer{Status: resp.StatusCode, Body: raw}, nil
}

// ErrorOf is the error a non-2xx answer carries: its error body's code, message, hint and
// details. An answer without one is DEPENDENCY_UNAVAILABLE for 5xx and INTERNAL otherwise.
func ErrorOf(a Answer) error {
	var body gen.ErrorBody
	if json.Unmarshal(a.Body, &body) == nil && body.Error.Code != "" {
		opts := []errs.Option{errs.WithMessage("%s", body.Error.Message)}
		if body.Error.Hint != nil {
			opts = append(opts, errs.WithHint(*body.Error.Hint))
		}
		for k, v := range body.Error.Details {
			opts = append(opts, errs.WithDetail(k, v))
		}
		code := gen.ErrorCode(body.Error.Code)
		if _, known := gen.Errors[code]; !known {
			return errs.New(gen.ErrInternal, append(opts, errs.WithDetail("gatewayCode", body.Error.Code))...)
		}
		return errs.New(code, opts...)
	}
	if a.Status >= 500 {
		return errs.New(gen.ErrDependencyUnavailable, errs.WithMessage("The gateway answered %d.", a.Status))
	}
	return errs.New(gen.ErrInternal, errs.WithMessage("The gateway answered %d without an error body.", a.Status))
}

// Whoami returns the caller's principal and scopes.
func (c *Client) Whoami(ctx context.Context, credential string) (gen.Whoami, error) {
	var w gen.Whoami
	a, err := c.Do(ctx, credential, http.MethodGet, "/v1/whoami", nil, nil)
	if err != nil {
		return w, err
	}
	if a.Status != http.StatusOK {
		return w, ErrorOf(a)
	}
	if err := json.Unmarshal(a.Body, &w); err != nil {
		return w, errs.Wrap(gen.ErrInternal, err, errs.WithMessage("The gateway's whoami answer isn't what this service expects."))
	}
	return w, nil
}
