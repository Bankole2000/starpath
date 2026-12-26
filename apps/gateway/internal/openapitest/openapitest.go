// Package openapitest checks the gateway's responses against packages/contracts
// openapi/gateway.v1.yaml in tests (TC-028; apps/gateway/AGENTS.md: every response in the
// tests is validated against the contract). A response passes when the operation declares
// its status, every declared header that is present (or marked required) matches its schema,
// and the body has a declared media type and matches its schema. As in OpenAPI, declared
// headers are optional unless required; tests assert the headers they expect themselves.
package openapitest

import (
	"bytes"
	"encoding/json"
	"fmt"
	"mime"
	"net/http"
	"path"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/goccy/go-yaml"
	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/Bankole2000/starpath/packages/contracts"
)

var (
	loadOnce sync.Once
	doc      map[string]any
	loadErr  error
)

func load() (map[string]any, error) {
	loadOnce.Do(func() {
		raw, err := contracts.OpenAPI(contracts.OpenAPIGateway)
		if err != nil {
			loadErr = err
			return
		}
		loadErr = yaml.Unmarshal(raw, &doc)
	})
	return doc, loadErr
}

// Check fails t unless resp, with body, is a response the contract allows for method and
// route (a path as the contract writes it, e.g. /v1/whoami).
func Check(t testing.TB, method, route string, resp *http.Response, body []byte) {
	t.Helper()
	if err := Validate(method, route, resp.StatusCode, resp.Header, body); err != nil {
		t.Errorf("%s %s answered %d, which doesn't match gateway.v1.yaml: %v\nbody: %s", method, route, resp.StatusCode, err, body)
	}
}

// Validate is Check returning the problem, for a response with status, header and body.
func Validate(method, route string, status int, header http.Header, body []byte) error {
	d, err := load()
	if err != nil {
		return fmt.Errorf("load the contract: %w", err)
	}
	op, ok := lookup(d, "paths", route, strings.ToLower(method))
	if !ok {
		return fmt.Errorf("the contract has no operation %s %s", method, route)
	}
	responses, _ := op.(map[string]any)["responses"].(map[string]any)
	r, ok := responses[strconv.Itoa(status)]
	if !ok {
		if r, ok = responses["default"]; !ok {
			return fmt.Errorf("status %d is not declared", status)
		}
	}
	declared, err := resolve(d, r)
	if err != nil {
		return err
	}
	headers, _ := declared["headers"].(map[string]any)
	for name, h := range headers {
		hdr, err := resolve(d, h)
		if err != nil {
			return err
		}
		if err := checkHeader(name, header.Get(name), hdr); err != nil {
			return err
		}
	}
	content, _ := declared["content"].(map[string]any)
	if len(content) == 0 {
		if len(bytes.TrimSpace(body)) > 0 {
			return fmt.Errorf("the response declares no body but has one")
		}
		return nil
	}
	mediaType, _, err := mime.ParseMediaType(header.Get("Content-Type"))
	if err != nil {
		return fmt.Errorf("content type %q: %w", header.Get("Content-Type"), err)
	}
	media, ok := content[mediaType].(map[string]any)
	if !ok {
		return fmt.Errorf("media type %s is not declared", mediaType)
	}
	schema, _ := media["schema"].(map[string]any)
	if mediaType != "application/json" && !strings.HasSuffix(mediaType, "+json") {
		if schema["type"] != "string" {
			return fmt.Errorf("%s bodies are only checked against type string", mediaType)
		}
		return nil
	}
	return checkJSON(schema, body)
}

func checkHeader(name, value string, hdr map[string]any) error {
	if value == "" {
		if hdr["required"] == true {
			return fmt.Errorf("header %s is required but missing", name)
		}
		return nil
	}
	schema, _ := hdr["schema"].(map[string]any)
	if c, ok := schema["const"]; ok && fmt.Sprint(c) != value {
		return fmt.Errorf("header %s is %q, want %v", name, value, c)
	}
	if schema["type"] == "integer" {
		n, err := strconv.Atoi(value)
		if err != nil {
			return fmt.Errorf("header %s is %q, not an integer", name, value)
		}
		if minimum, ok := number(schema["minimum"]); ok && float64(n) < minimum {
			return fmt.Errorf("header %s is %d, below %v", name, n, minimum)
		}
	}
	return nil
}

func checkJSON(schema map[string]any, body []byte) error {
	if ref, ok := schema["$ref"].(string); ok {
		if !strings.HasPrefix(ref, "../schemas/") {
			return fmt.Errorf("unsupported schema reference %q", ref)
		}
		return contracts.ValidateJSON(path.Base(ref), body)
	}
	raw, err := json.Marshal(schema)
	if err != nil {
		return err
	}
	if bytes.Contains(raw, []byte(`"$ref"`)) {
		return fmt.Errorf("inline schemas with references are not supported here")
	}
	sch, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
	if err != nil {
		return err
	}
	c := jsonschema.NewCompiler()
	if err := c.AddResource("inline.json", sch); err != nil {
		return err
	}
	compiled, err := c.Compile("inline.json")
	if err != nil {
		return err
	}
	inst, err := jsonschema.UnmarshalJSON(bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("the body is not JSON: %w", err)
	}
	return compiled.Validate(inst)
}

// resolve follows a local $ref (#/components/…) to the object it names.
func resolve(d map[string]any, v any) (map[string]any, error) {
	m, ok := v.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("not an object: %v", v)
	}
	ref, ok := m["$ref"].(string)
	if !ok {
		return m, nil
	}
	parts := strings.Split(strings.TrimPrefix(ref, "#/"), "/")
	target, ok := lookup(d, parts...)
	if !ok {
		return nil, fmt.Errorf("unresolved reference %q", ref)
	}
	return resolve(d, target)
}

func lookup(d map[string]any, keys ...string) (any, bool) {
	var cur any = d
	for _, k := range keys {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil, false
		}
		if cur, ok = m[k]; !ok {
			return nil, false
		}
	}
	return cur, true
}

func number(v any) (float64, bool) {
	switch n := v.(type) {
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case uint64:
		return float64(n), true
	case float64:
		return n, true
	}
	return 0, false
}
