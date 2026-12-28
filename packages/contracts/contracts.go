// Package contracts holds Starpath's interface contracts (ADR-009): the JSON Schemas in
// schemas/, the error-code registry in errors.json, and Go types generated from them in
// the gen package. Every interface (CLI, pipeline, and from M2 the REST and MCP servers)
// validates its input and output against these schemas, so they cannot drift apart.
package contracts

import (
	"bytes"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/Bankole2000/starpath/packages/contracts/gen"
	"golang.org/x/text/language"
	"golang.org/x/text/message"
)

// printer renders validation messages in English.
var printer = message.NewPrinter(language.English)

//go:generate go run ./internal/gentypes -schemas schemas -out gen/types.go
//go:generate go run ./internal/generrors -in errors.json -go gen/errors.go -md errors.md

// Schema file names.
const (
	SchemaConfig             = "config.v1.json"
	SchemaError              = "error.v1.json"
	SchemaStatus             = "status.v1.json"
	SchemaDatasetVersion     = "dataset-version.v1.json"
	SchemaInitResult         = "init-result.v1.json"
	SchemaConfigValidation   = "config-validation.v1.json"
	SchemaDoctorReport       = "doctor-report.v1.json"
	SchemaMigrationResult    = "migration-result.v1.json"
	SchemaDatasetVersionList = "dataset-version-list.v1.json"
	SchemaDatasetCheck       = "dataset-check.v1.json"
	SchemaLogs               = "logs.v1.json"
	SchemaDownResult         = "down-result.v1.json"

	// M2: gateway identity API (openapi/gateway.v1.yaml).
	SchemaScope             = "scope.v1.json"
	SchemaApplication       = "application.v1.json"
	SchemaApplicationList   = "application-list.v1.json"
	SchemaApplicationCreate = "application-create.v1.json"
	SchemaApplicationUpdate = "application-update.v1.json"
	SchemaAgent             = "agent.v1.json"
	SchemaAgentList         = "agent-list.v1.json"
	SchemaAgentCreate       = "agent-create.v1.json"
	SchemaAgentUpdate       = "agent-update.v1.json"
	SchemaCredential        = "credential.v1.json"        //nolint:gosec // a schema file name, not a credential
	SchemaCredentialList    = "credential-list.v1.json"   //nolint:gosec // a schema file name, not a credential
	SchemaCredentialCreate  = "credential-create.v1.json" //nolint:gosec // a schema file name, not a credential
	SchemaIssuedCredential  = "issued-credential.v1.json" //nolint:gosec // a schema file name, not a credential
	SchemaAuditRecord       = "audit-record.v1.json"
	SchemaAuditRecordList   = "audit-record-list.v1.json"
	SchemaWhoami            = "whoami.v1.json"

	// M2: approvals, meta and the MCP tools (TASK-015).
	SchemaApprovalRequest        = "approval-request.v1.json"
	SchemaApprovalRequestList    = "approval-request-list.v1.json"
	SchemaApprovalDecision       = "approval-decision.v1.json"
	SchemaMeta                   = "meta.v1.json"
	SchemaAuditSearch            = "audit-search.v1.json"
	SchemaRevokeCredentialResult = "revoke-credential-result.v1.json" //nolint:gosec // a schema file name, not a credential

	// M2: CLI remote profiles (TASK-023).
	SchemaProfile     = "profile.v1.json"
	SchemaProfileList = "profile-list.v1.json"

	// M2: CLI MCP commands (TASK-025).
	SchemaMCPTool         = "mcp-tool.v1.json"
	SchemaMCPToolList     = "mcp-tool-list.v1.json"
	SchemaMCPClientConfig = "mcp-client-config.v1.json"
	SchemaMCPTestResult   = "mcp-test-result.v1.json"
)

// OperatorOnlyScopes are held only by operators and never granted to an application or agent
// (docs/ROADMAP.md, M2 wave contract). Every scope is a value of gen.Scope (scope.v1.json).
var OperatorOnlyScopes = []gen.Scope{gen.ScopeApprovalsDecide}

//go:embed schemas/*.json
var schemaFiles embed.FS

// OpenAPI document file names (openapi/).
const (
	// OpenAPIGateway is the gateway's REST API (docs/ROADMAP.md, M2 wave contract).
	OpenAPIGateway = "gateway.v1.yaml"
)

//go:embed openapi/*.yaml
var openapiFiles embed.FS

// OpenAPI returns the raw text of an embedded OpenAPI document, e.g. for the gateway to serve.
// Its schema references point to "../schemas/<name>".
func OpenAPI(name string) ([]byte, error) {
	return openapiFiles.ReadFile("openapi/" + name)
}

// SchemaBaseURL is the prefix of every schema's $id.
const SchemaBaseURL = "https://github.com/Bankole2000/starpath/packages/contracts/schemas/"

var (
	compileOnce sync.Once
	compiled    map[string]*jsonschema.Schema
	compileErr  error
)

// SchemaNames lists the embedded schema files.
func SchemaNames() []string {
	entries, _ := schemaFiles.ReadDir("schemas")
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	return names
}

// SchemaJSON returns the raw text of an embedded schema, e.g. for `starpath docs --json`.
func SchemaJSON(name string) ([]byte, error) {
	return schemaFiles.ReadFile("schemas/" + name)
}

func compileAll() (map[string]*jsonschema.Schema, error) {
	compileOnce.Do(func() {
		c := jsonschema.NewCompiler()
		c.DefaultDraft(jsonschema.Draft2020)
		c.AssertFormat()
		names := SchemaNames()
		for _, name := range names {
			raw, err := SchemaJSON(name)
			if err != nil {
				compileErr = err
				return
			}
			doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
			if err != nil {
				compileErr = fmt.Errorf("%s: %w", name, err)
				return
			}
			if err := c.AddResource(SchemaBaseURL+name, doc); err != nil {
				compileErr = fmt.Errorf("%s: %w", name, err)
				return
			}
		}
		// Each MCP tool's input and output schema, under MCPBaseURL so that their
		// "../schemas/<name>" references resolve to the files above.
		m, err := LoadMCPManifest()
		if err != nil {
			compileErr = err
			return
		}
		urls := map[string]string{}
		for _, name := range names {
			urls[name] = SchemaBaseURL + name
		}
		for _, t := range m.Tools {
			for kind, raw := range map[string]json.RawMessage{"input": t.InputSchema, "output": t.OutputSchema} {
				key := toolSchemaKey(t.Name, kind)
				doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
				if err != nil {
					compileErr = fmt.Errorf("%s: %w", key, err)
					return
				}
				url := MCPBaseURL + t.Name + "." + kind + ".json"
				if err := c.AddResource(url, doc); err != nil {
					compileErr = fmt.Errorf("%s: %w", key, err)
					return
				}
				urls[key] = url
			}
		}
		compiled = map[string]*jsonschema.Schema{}
		for key, url := range urls {
			s, err := c.Compile(url)
			if err != nil {
				compileErr = fmt.Errorf("%s: %w", key, err)
				return
			}
			compiled[key] = s
		}
	})
	return compiled, compileErr
}

// Problem is one way a document breaks its schema.
type Problem struct {
	// Path is the JSON Pointer of the offending value, e.g. "/deployment/name" ("" for the root).
	Path string `json:"path"`
	// Message says what is wrong.
	Message string `json:"message"`
}

// ValidationError lists every problem found in a document.
type ValidationError struct {
	Schema   string
	Problems []Problem
}

func (e *ValidationError) Error() string {
	parts := make([]string, len(e.Problems))
	for i, p := range e.Problems {
		path := p.Path
		if path == "" {
			path = "/"
		}
		parts[i] = path + ": " + p.Message
	}
	return fmt.Sprintf("%s: %d problem(s): %s", e.Schema, len(e.Problems), strings.Join(parts, "; "))
}

// Validate checks a decoded document (from encoding/json-style decoding: maps, slices,
// strings, float64 or json.Number, bools, nil) against the named schema. It returns a
// *ValidationError listing every problem, or nil.
func Validate(schema string, doc any) error {
	all, err := compileAll()
	if err != nil {
		return err
	}
	s, ok := all[schema]
	if !ok {
		return fmt.Errorf("contracts: unknown schema %q", schema)
	}
	err = s.Validate(doc)
	if err == nil {
		return nil
	}
	var verr *jsonschema.ValidationError
	if !errors.As(err, &verr) {
		return err
	}
	problems := leafProblems(verr)
	sort.SliceStable(problems, func(i, j int) bool { return problems[i].Path < problems[j].Path })
	return &ValidationError{Schema: schema, Problems: problems}
}

// ValidateJSON decodes JSON text and validates it against the named schema.
func ValidateJSON(schema string, data []byte) error {
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(data))
	if err != nil {
		return &ValidationError{Schema: schema, Problems: []Problem{{Path: "", Message: "not valid JSON: " + err.Error()}}}
	}
	return Validate(schema, doc)
}

// leafProblems flattens the error tree to its most specific causes.
func leafProblems(e *jsonschema.ValidationError) []Problem {
	if len(e.Causes) == 0 {
		return []Problem{{Path: pointer(e.InstanceLocation), Message: e.ErrorKind.LocalizedString(printer)}}
	}
	var out []Problem
	for _, c := range e.Causes {
		out = append(out, leafProblems(c)...)
	}
	return out
}

func pointer(loc []string) string {
	if len(loc) == 0 {
		return ""
	}
	var b strings.Builder
	for _, part := range loc {
		b.WriteString("/")
		b.WriteString(strings.NewReplacer("~", "~0", "/", "~1").Replace(part))
	}
	return b.String()
}
