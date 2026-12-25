package contracts_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/goccy/go-yaml"
	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/Bankole2000/starpath/packages/contracts"
	"github.com/Bankole2000/starpath/packages/contracts/gen"
)

// publicPaths are the only operations that need no credential (docs/ROADMAP.md, M2 wave contract).
var publicPaths = []string{"/healthz", "/v1/meta", "/v1/openapi.yaml", "/v1/schemas/{name}"}

var httpMethods = []string{"get", "put", "post", "delete", "options", "head", "patch", "trace"}

// loadOpenAPI decodes an embedded OpenAPI document into JSON-model values (maps, slices,
// json.Number, strings, bools), as the JSON Schema validator expects.
func loadOpenAPI(t *testing.T, name string) map[string]any {
	t.Helper()
	raw, err := contracts.OpenAPI(name)
	if err != nil {
		t.Fatal(err)
	}
	var y any
	if err := yaml.Unmarshal(raw, &y); err != nil {
		t.Fatalf("%s is not valid YAML: %v", name, err)
	}
	js, err := json.Marshal(y)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(js))
	if err != nil {
		t.Fatal(err)
	}
	m, ok := doc.(map[string]any)
	if !ok {
		t.Fatalf("%s is not an object", name)
	}
	return m
}

func TestOpenAPIIsValidOpenAPI31(t *testing.T) {
	f, err := os.Open(filepath.Join("testdata", "openapi-3.1.schema.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	meta, err := jsonschema.UnmarshalJSON(f)
	if err != nil {
		t.Fatal(err)
	}
	c := jsonschema.NewCompiler()
	const id = "https://spec.openapis.org/oas/3.1/schema/2022-10-07"
	if err := c.AddResource(id, meta); err != nil {
		t.Fatal(err)
	}
	s, err := c.Compile(id)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Validate(loadOpenAPI(t, contracts.OpenAPIGateway)); err != nil {
		t.Fatalf("%s is not a valid OpenAPI 3.1 document: %v", contracts.OpenAPIGateway, err)
	}
}

// walk calls fn for every object in the document, with its JSON pointer.
func walk(v any, path string, fn func(path string, obj map[string]any)) {
	switch x := v.(type) {
	case map[string]any:
		fn(path, x)
		for k, c := range x {
			walk(c, path+"/"+strings.NewReplacer("~", "~0", "/", "~1").Replace(k), fn)
		}
	case []any:
		for i, c := range x {
			walk(c, path+"/"+strconv.Itoa(i), fn)
		}
	}
}

// resolvePointer follows a JSON pointer ("#/a/b") inside doc.
func resolvePointer(doc any, ptr string) (any, bool) {
	cur := doc
	for _, part := range strings.Split(strings.TrimPrefix(ptr, "#/"), "/") {
		part = strings.NewReplacer("~1", "/", "~0", "~").Replace(part)
		m, ok := cur.(map[string]any)
		if !ok {
			return nil, false
		}
		if cur, ok = m[part]; !ok {
			return nil, false
		}
	}
	return cur, true
}

func TestOpenAPIReferencesResolve(t *testing.T) {
	doc := loadOpenAPI(t, contracts.OpenAPIGateway)
	schemas := contracts.SchemaNames()
	walk(doc, "", func(path string, obj map[string]any) {
		ref, ok := obj["$ref"].(string)
		if !ok {
			return
		}
		switch {
		case strings.HasPrefix(ref, "#/"):
			if _, ok := resolvePointer(doc, ref); !ok {
				t.Errorf("%s: $ref %s does not resolve", path, ref)
			}
		case strings.HasPrefix(ref, "../schemas/"):
			file, frag, _ := strings.Cut(strings.TrimPrefix(ref, "../schemas/"), "#")
			if !slices.Contains(schemas, file) {
				t.Errorf("%s: $ref %s names no schema in schemas/", path, ref)
				return
			}
			if frag != "" {
				raw, _ := contracts.SchemaJSON(file)
				var sdoc any
				_ = json.Unmarshal(raw, &sdoc)
				if _, ok := resolvePointer(sdoc, "#"+frag); !ok {
					t.Errorf("%s: $ref %s does not resolve", path, ref)
				}
			}
		default:
			t.Errorf("%s: $ref %s must be local (#/…) or a schema file (../schemas/…)", path, ref)
		}
	})
}

// operations lists every operation with its path and method.
func operations(doc map[string]any) map[string]map[string]any {
	out := map[string]map[string]any{}
	paths, _ := doc["paths"].(map[string]any)
	for p, item := range paths {
		im, _ := item.(map[string]any)
		for _, m := range httpMethods {
			if op, ok := im[m].(map[string]any); ok {
				out[strings.ToUpper(m)+" "+p] = op
			}
		}
	}
	return out
}

func TestOpenAPISecurityAndErrors(t *testing.T) {
	doc := loadOpenAPI(t, contracts.OpenAPIGateway)
	scopes := map[string]bool{}
	raw, _ := contracts.SchemaJSON(contracts.SchemaScope)
	var scopeSchema struct {
		Enum []string `json:"enum"`
	}
	if err := json.Unmarshal(raw, &scopeSchema); err != nil {
		t.Fatal(err)
	}
	for _, s := range scopeSchema.Enum {
		scopes[s] = true
	}
	ids := map[string]string{}
	for name, op := range operations(doc) {
		id, _ := op["operationId"].(string)
		if id == "" {
			t.Errorf("%s has no operationId", name)
		} else if other, dup := ids[id]; dup {
			t.Errorf("%s and %s share operationId %s", name, other, id)
		}
		ids[id] = name
		responses, _ := op["responses"].(map[string]any)
		security, hasOwn := op["security"].([]any)
		public := hasOwn && len(security) == 0
		if public {
			_, path, _ := strings.Cut(name, " ")
			if !slices.Contains(publicPaths, path) {
				t.Errorf("%s is unauthenticated; only %v may be", name, publicPaths)
			}
			continue
		}
		if !hasOwn {
			t.Errorf("%s must state its security requirement (and scope)", name)
		}
		for _, req := range security {
			rm, _ := req.(map[string]any)
			list, ok := rm["bearer"].([]any)
			if !ok {
				t.Errorf("%s: security requirement %v is not the bearer scheme", name, req)
			}
			for _, s := range list {
				if !scopes[s.(string)] {
					t.Errorf("%s: scope %v is not in scope.v1.json", name, s)
				}
			}
		}
		for _, want := range []string{"401", "429", "500", "503"} {
			if _, ok := responses[want]; !ok {
				t.Errorf("%s has no %s response", name, want)
			}
		}
	}

	// Error response examples use registered codes with the status they are listed under.
	comps, _ := doc["components"].(map[string]any)
	resps, _ := comps["responses"].(map[string]any)
	statusOf := map[string]string{}
	for name, op := range operations(doc) {
		responses, _ := op["responses"].(map[string]any)
		for status, r := range responses {
			if rm, ok := r.(map[string]any); ok {
				if ref, ok := rm["$ref"].(string); ok {
					key := strings.TrimPrefix(ref, "#/components/responses/")
					if prev, seen := statusOf[key]; seen && prev != status {
						t.Errorf("%s uses %s as %s, elsewhere as %s", name, key, status, prev)
					}
					statusOf[key] = status
				}
			}
		}
	}
	for key, r := range resps {
		ex, ok := resolvePointer(r, "#/content/application~1json/example")
		if !ok {
			t.Errorf("response %s has no example", key)
			continue
		}
		if ref, _ := resolvePointer(r, "#/content/application~1json/schema/$ref"); ref != "../schemas/"+contracts.SchemaError {
			continue // not an error response (e.g. ApprovalPending); its example is checked against its own schema
		}
		if err := contracts.Validate(contracts.SchemaError, ex); err != nil {
			t.Errorf("response %s example: %v", key, err)
			continue
		}
		code, _ := resolvePointer(ex, "#/error/code")
		info, ok := gen.Errors[gen.ErrorCode(code.(string))]
		if !ok {
			t.Errorf("response %s example uses unregistered code %v", key, code)
			continue
		}
		if status, used := statusOf[key]; used && strconv.Itoa(info.HTTPStatus) != status {
			t.Errorf("response %s is listed as %s but %s has HTTP status %d", key, status, code, info.HTTPStatus)
		}
	}
}

func TestOpenAPIExamplesMatchTheirSchemas(t *testing.T) {
	doc := loadOpenAPI(t, contracts.OpenAPIGateway)
	n := 0
	walk(doc, "", func(path string, obj map[string]any) {
		ex, hasEx := obj["example"]
		schema, hasSchema := obj["schema"].(map[string]any)
		if !hasEx || !hasSchema {
			return
		}
		ref, _ := schema["$ref"].(string)
		file, frag, _ := strings.Cut(strings.TrimPrefix(ref, "../schemas/"), "#")
		if !strings.HasPrefix(ref, "../schemas/") || frag != "" {
			return
		}
		n++
		if err := contracts.Validate(file, ex); err != nil {
			t.Errorf("%s: example breaks %s: %v", path, file, err)
		}
	})
	if n == 0 {
		t.Fatal("no examples checked")
	}
}

func TestErrorCodesUsedOverHTTPHaveAStatus(t *testing.T) {
	for _, code := range []gen.ErrorCode{gen.ErrAuthUnauthenticated, gen.ErrAuthForbidden, gen.ErrNotFound, gen.ErrValidationFailed,
		gen.ErrConflict, gen.ErrRateLimited, gen.ErrDependencyUnavailable, gen.ErrInternal, gen.ErrApprovalAlreadyDecided} {
		info := gen.Errors[code]
		if info.HTTPStatus == 0 {
			t.Errorf("%s has no HTTP status", code)
		}
		want := 1
		if code == gen.ErrDependencyUnavailable {
			want = 4 // like M1's DATABASE_UNAVAILABLE: a service can't be reached
		}
		if info.ExitCode != want {
			t.Errorf("%s: exit code %d; the M2 wave contract gives %d", code, info.ExitCode, want)
		}
	}
}

// The approval flow (docs/ROADMAP.md, M2 wave contract): the endpoints exist, deciding needs
// approvals:decide, and every action an approval policy can cover answers 202 with the request.
func TestOpenAPIApprovals(t *testing.T) {
	ops := operations(loadOpenAPI(t, contracts.OpenAPIGateway))
	for _, name := range []string{"GET /v1/approvals", "GET /v1/approvals/{id}"} {
		if _, ok := ops[name]; !ok {
			t.Errorf("%s is missing", name)
		}
	}
	for _, name := range []string{"POST /v1/approvals/{id}/approve", "POST /v1/approvals/{id}/decline"} {
		op, ok := ops[name]
		if !ok {
			t.Errorf("%s is missing", name)
			continue
		}
		security, _ := op["security"].([]any)
		if len(security) != 1 || fmt.Sprint(security[0]) != "map[bearer:[approvals:decide]]" {
			t.Errorf("%s: security %v, want bearer approvals:decide only", name, security)
		}
		if ref, _ := resolvePointer(op, "#/responses/409/$ref"); ref != "#/components/responses/AlreadyDecided" {
			t.Errorf("%s: 409 is %v, want AlreadyDecided", name, ref)
		}
	}
	for _, name := range []string{"POST /v1/agents", "PATCH /v1/agents/{id}", "POST /v1/credentials", "POST /v1/credentials/{id}/revoke"} {
		if ref, _ := resolvePointer(ops[name], "#/responses/202/$ref"); ref != "#/components/responses/ApprovalPending" {
			t.Errorf("%s: 202 is %v, want ApprovalPending", name, ref)
		}
	}
	if gen.Errors[gen.ErrApprovalAlreadyDecided].HTTPStatus != 409 {
		t.Error("APPROVAL_ALREADY_DECIDED must be 409")
	}
	if gen.Errors[gen.ErrApprovalRequired].ExitCode != 5 {
		t.Error("a pending approval exits 5")
	}
}
