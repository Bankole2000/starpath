package contracts_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/Bankole2000/starpath/packages/contracts"
	"github.com/Bankole2000/starpath/packages/contracts/gen"
)

func manifest(t *testing.T) *contracts.MCPManifest {
	t.Helper()
	m, err := contracts.LoadMCPManifest()
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// The tools, resources and prompt the M2 wave contract (docs/ROADMAP.md) lists, with their scopes.
func TestMCPManifestMatchesTheWaveContract(t *testing.T) {
	m := manifest(t)
	if !regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`).MatchString(m.ProtocolRevision) {
		t.Errorf("protocolRevision %q is not a dated MCP revision", m.ProtocolRevision)
	}
	if m.SDK.Module != "github.com/modelcontextprotocol/go-sdk" || !strings.HasPrefix(m.SDK.Version, "v") {
		t.Errorf("sdk %+v: want the official MCP Go SDK at a tagged version", m.SDK)
	}
	if m.ErrorSchema != "../schemas/"+contracts.SchemaError {
		t.Errorf("errorSchema %q", m.ErrorSchema)
	}
	wantTools := map[string]gen.Scope{
		"whoami":            "",
		"get_health":        gen.ScopeHealthRead,
		"search_audit":      gen.ScopeAuditRead,
		"revoke_credential": gen.ScopeCredentialsRevoke,
		"get_approval":      "",
	}
	if len(m.Tools) != len(wantTools) {
		t.Errorf("%d tools, want %d", len(m.Tools), len(wantTools))
	}
	for name, scope := range wantTools {
		tool, ok := m.Tool(name)
		if !ok {
			t.Errorf("tool %s is missing", name)
			continue
		}
		if tool.RequiredScope != scope {
			t.Errorf("tool %s needs %q, want %q", name, tool.RequiredScope, scope)
		}
		if tool.Title == "" || tool.Description == "" {
			t.Errorf("tool %s needs a title and description", name)
		}
	}
	if rc, _ := m.Tool("revoke_credential"); !rc.Annotations.DestructiveHint || rc.Annotations.ReadOnlyHint {
		t.Error("revoke_credential must be marked destructive")
	}
	var uris []string
	for _, r := range m.Resources {
		uris = append(uris, r.URI)
		if r.Schema != "" && !slices.Contains(contracts.SchemaNames(), strings.TrimPrefix(r.Schema, "../schemas/")) {
			t.Errorf("resource %s: schema %s is not in schemas/", r.URI, r.Schema)
		}
	}
	slices.Sort(uris)
	if !slices.Equal(uris, []string{"starpath://openapi/gateway.v1", "starpath://status"}) {
		t.Errorf("resources %v", uris)
	}
	if len(m.Prompts) != 1 || m.Prompts[0].Name != "diagnose_deployment" {
		t.Fatalf("prompts %+v, want diagnose_deployment", m.Prompts)
	}
	for _, used := range m.Prompts[0].Uses {
		if _, ok := m.Tool(used); !ok {
			t.Errorf("diagnose_deployment uses unknown tool %s", used)
		}
	}
	// Every scope named is a scope, and none is operator-only (agents use these tools).
	scopes := []gen.Scope{}
	for _, tool := range m.Tools {
		scopes = append(scopes, tool.RequiredScope)
	}
	for _, r := range m.Resources {
		scopes = append(scopes, r.RequiredScope)
	}
	for _, s := range scopes {
		if s == "" {
			continue
		}
		if err := contracts.Validate(contracts.SchemaScope, string(s)); err != nil {
			t.Errorf("scope %s: %v", s, err)
		}
		if slices.Contains(contracts.OperatorOnlyScopes, s) {
			t.Errorf("scope %s is operator-only", s)
		}
	}
}

// MCP requires every tool's input and output schema to be an object schema.
func TestMCPToolSchemasAreObjects(t *testing.T) {
	for _, tool := range manifest(t).Tools {
		for kind, raw := range map[string]json.RawMessage{"input": tool.InputSchema, "output": tool.OutputSchema} {
			var s struct {
				Type string `json:"type"`
			}
			if err := json.Unmarshal(raw, &s); err != nil || s.Type != "object" {
				t.Errorf("%s %s schema: type %q, want object (%v)", tool.Name, kind, s.Type, err)
			}
		}
	}
}

// Every tool has valid and invalid examples for its input and output (examples/mcp/<tool>/).
func TestMCPToolExamples(t *testing.T) {
	type invalidCase struct {
		Description string          `json:"description"`
		ExpectPaths []string        `json:"expectPaths"`
		Document    json.RawMessage `json:"document"`
	}
	validate := map[string]func(string, any) error{
		"input":  contracts.ValidateToolInput,
		"output": contracts.ValidateToolOutput,
	}
	for _, tool := range manifest(t).Tools {
		dir := filepath.Join("examples", "mcp", tool.Name)
		for _, kind := range []string{"input", "output"} {
			valid, _ := filepath.Glob(filepath.Join(dir, kind+"-valid-*.json"))
			if len(valid) == 0 {
				t.Errorf("%s: no %s-valid-*.json in %s", tool.Name, kind, dir)
			}
			for _, f := range valid {
				var doc any
				if err := json.Unmarshal(mustRead(t, f), &doc); err != nil {
					t.Fatalf("%s: %v", f, err)
				}
				if err := validate[kind](tool.Name, doc); err != nil {
					t.Errorf("%s: valid example rejected: %v", f, err)
				}
			}
			f := filepath.Join(dir, kind+"-invalid-cases.json")
			if _, err := os.Stat(f); err != nil {
				t.Errorf("%s: no %s", tool.Name, f)
				continue
			}
			var cases []invalidCase
			if err := json.Unmarshal(mustRead(t, f), &cases); err != nil {
				t.Fatalf("%s: %v", f, err)
			}
			if len(cases) == 0 {
				t.Errorf("%s has no cases", f)
			}
			for _, c := range cases {
				var doc any
				if err := json.Unmarshal(c.Document, &doc); err != nil {
					t.Fatalf("%s %q: %v", f, c.Description, err)
				}
				err := validate[kind](tool.Name, doc)
				var verr *contracts.ValidationError
				if !errors.As(err, &verr) {
					t.Errorf("%s %s %q: want a ValidationError, got %v", tool.Name, kind, c.Description, err)
					continue
				}
				var paths []string
				for _, p := range verr.Problems {
					paths = append(paths, p.Path)
				}
				for _, want := range c.ExpectPaths {
					if !slices.Contains(paths, want) {
						t.Errorf("%s %s %q: no problem at %q; got %q", tool.Name, kind, c.Description, want, paths)
					}
				}
			}
		}
	}
}

func TestValidateUnknownTool(t *testing.T) {
	if err := contracts.ValidateToolInput("nope", map[string]any{}); err == nil {
		t.Fatal("want an error for an unknown tool")
	}
}

// The pinned protocol revision is recorded where docs/ROADMAP.md says (TECHNICAL.md, Components).
func TestMCPProtocolRevisionIsRecordedInTechnical(t *testing.T) {
	doc := string(mustRead(t, filepath.Join("..", "..", "docs", "TECHNICAL.md")))
	m := manifest(t)
	for _, want := range []string{m.ProtocolRevision, m.SDK.Version} {
		if !strings.Contains(doc, want) {
			t.Errorf("docs/TECHNICAL.md does not mention %s from mcp/tools.v1.json", want)
		}
	}
}
