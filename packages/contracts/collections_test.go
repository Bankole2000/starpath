package contracts_test

import (
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/Bankole2000/starpath/packages/contracts"
)

// bruRequest is what the test reads from one Bruno request file.
type bruRequest struct {
	file, method, url, operationID, body string
	auth                                 bool
}

var (
	bruMethod = regexp.MustCompile(`(?m)^(get|post|patch|put|delete) \{\n  url: (\S+)\n  body: (json|none)\n  auth: (bearer|none)\n\}`)
	bruOpID   = regexp.MustCompile(`(?m)^  operationId: (\S+)$`)
	bruBody   = regexp.MustCompile(`(?s)\nbody:json \{\n(.*?)\n\}\n`)
	bruVar    = regexp.MustCompile(`\{\{(\w+)\}\}`)
)

func readCollection(t *testing.T) []bruRequest {
	t.Helper()
	var out []bruRequest
	err := filepath.WalkDir(filepath.Join("collections", "gateway"), func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".bru") || filepath.Base(filepath.Dir(p)) == "environments" ||
			filepath.Base(p) == "collection.bru" {
			return err
		}
		raw, err := os.ReadFile(p) //nolint:gosec // files of this package's collection
		if err != nil {
			return err
		}
		text := strings.ReplaceAll(string(raw), "\r\n", "\n")
		m := bruMethod.FindStringSubmatch(text)
		id := bruOpID.FindStringSubmatch(text)
		if m == nil || id == nil {
			t.Errorf("%s: no request block or operationId", p)
			return nil
		}
		r := bruRequest{file: p, method: strings.ToUpper(m[1]), url: m[2], operationID: id[1], auth: m[4] == "bearer"}
		if m[3] == "json" {
			b := bruBody.FindStringSubmatch(text)
			if b == nil {
				t.Errorf("%s: body json without a body:json block", p)
				return nil
			}
			r.body = b[1]
		}
		out = append(out, r)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// The API client collection has one request per operation of gateway.v1.yaml, with its
// method, path and credential, and every example body matches the operation's request
// schema.
func TestTheCollectionCoversEveryOperation(t *testing.T) {
	doc := loadOpenAPI(t, contracts.OpenAPIGateway)
	ops := operations(doc)
	byID := map[string]string{} // operationId → "METHOD /path"
	for key, op := range ops {
		id, _ := op["operationId"].(string)
		byID[id] = key
	}
	seen := map[string]bool{}
	for _, r := range readCollection(t) {
		key, ok := byID[r.operationID]
		if !ok {
			t.Errorf("%s: operationId %s is not in the contract", r.file, r.operationID)
			continue
		}
		if seen[r.operationID] {
			t.Errorf("%s: a second request for %s", r.file, r.operationID)
		}
		seen[r.operationID] = true
		method, route, _ := strings.Cut(key, " ")
		p, _, _ := strings.Cut(strings.TrimPrefix(r.url, "{{baseUrl}}"), "?")
		pattern := "^" + regexp.MustCompile(`\\\{[^}]+\\\}`).ReplaceAllString(regexp.QuoteMeta(route), `\{\{\w+\}\}`) + "$"
		if r.method != method || !regexp.MustCompile(pattern).MatchString(p) {
			t.Errorf("%s: %s %s, want %s", r.file, r.method, p, key)
		}
		public := slices.Contains(publicPaths, route)
		if r.auth == public {
			t.Errorf("%s: auth %v, but the operation is public: %v", r.file, r.auth, public)
		}
		op := ops[key]
		if r.body == "" {
			if rb, ok := op["requestBody"].(map[string]any); ok && rb["required"] == true {
				t.Errorf("%s: %s needs a body", r.file, r.operationID)
			}
			continue
		}
		rb, _ := op["requestBody"].(map[string]any)
		content, _ := rb["content"].(map[string]any)
		media, _ := content["application/json"].(map[string]any)
		schema, _ := media["schema"].(map[string]any)
		ref, _ := schema["$ref"].(string)
		if ref == "" {
			t.Errorf("%s: %s takes no JSON body", r.file, r.operationID)
			continue
		}
		body := bruVar.ReplaceAllString(r.body, "0b9d2a64-6f3e-4c1a-9e7d-2f6b8c1d3e5a")
		if err := contracts.ValidateJSON(path.Base(ref), []byte(body)); err != nil {
			t.Errorf("%s: the example body doesn't match %s: %v", r.file, path.Base(ref), err)
		}
	}
	for id := range byID {
		if !seen[id] {
			t.Errorf("no request in collections/gateway for %s (%s)", id, byID[id])
		}
	}
	env, err := os.ReadFile(filepath.Join("collections", "gateway", "environments", "local.bru"))
	if err != nil || !strings.Contains(string(env), "baseUrl: http://127.0.0.1:19480") {
		t.Errorf("the local environment must use the gateway on 127.0.0.1:19480 (%v)", err)
	}
	if strings.Contains(string(env), "sp_") {
		t.Error("the local environment holds a credential")
	}
}
