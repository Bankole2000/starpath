package contracts_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Bankole2000/starpath/packages/contracts"
	"github.com/Bankole2000/starpath/packages/contracts/gen"
)

// Generated type for each schema, to check that valid examples decode into it strictly.
var typeFor = map[string]func() any{
	contracts.SchemaConfig:             func() any { return &gen.Config{} },
	contracts.SchemaError:              func() any { return &gen.ErrorBody{} },
	contracts.SchemaStatus:             func() any { return &gen.Status{} },
	contracts.SchemaDatasetVersion:     func() any { return &gen.DatasetVersion{} },
	contracts.SchemaInitResult:         func() any { return &gen.InitResult{} },
	contracts.SchemaConfigValidation:   func() any { return &gen.ConfigValidation{} },
	contracts.SchemaDoctorReport:       func() any { return &gen.DoctorReport{} },
	contracts.SchemaMigrationResult:    func() any { return &gen.MigrationResult{} },
	contracts.SchemaDatasetVersionList: func() any { return &gen.DatasetVersionList{} },
	contracts.SchemaDatasetCheck:       func() any { return &gen.DatasetCheck{} },
	contracts.SchemaLogs:               func() any { return &gen.Logs{} },
	contracts.SchemaDownResult:         func() any { return &gen.DownResult{} },
	contracts.SchemaScope:              func() any { return new(gen.Scope) },
	contracts.SchemaApplication:        func() any { return new(gen.Application) },
	contracts.SchemaApplicationList:    func() any { return new(gen.ApplicationList) },
	contracts.SchemaApplicationCreate:  func() any { return new(gen.ApplicationCreate) },
	contracts.SchemaApplicationUpdate:  func() any { return new(gen.ApplicationUpdate) },
	contracts.SchemaAgent:              func() any { return new(gen.Agent) },
	contracts.SchemaAgentList:          func() any { return new(gen.AgentList) },
	contracts.SchemaAgentCreate:        func() any { return new(gen.AgentCreate) },
	contracts.SchemaAgentUpdate:        func() any { return new(gen.AgentUpdate) },
	contracts.SchemaCredential:         func() any { return new(gen.Credential) },
	contracts.SchemaCredentialList:     func() any { return new(gen.CredentialList) },
	contracts.SchemaCredentialCreate:   func() any { return new(gen.CredentialCreate) },
	contracts.SchemaIssuedCredential:   func() any { return new(gen.IssuedCredential) },
	contracts.SchemaAuditRecord:        func() any { return new(gen.AuditRecord) },
	contracts.SchemaAuditRecordList:    func() any { return new(gen.AuditRecordList) },
	contracts.SchemaWhoami:             func() any { return new(gen.Whoami) },

	contracts.SchemaApprovalRequest:        func() any { return new(gen.ApprovalRequest) },
	contracts.SchemaApprovalRequestList:    func() any { return new(gen.ApprovalRequestList) },
	contracts.SchemaApprovalDecision:       func() any { return new(gen.ApprovalDecision) },
	contracts.SchemaMeta:                   func() any { return new(gen.Meta) },
	contracts.SchemaProfile:                func() any { return new(gen.Profile) },
	contracts.SchemaProfileList:            func() any { return new(gen.ProfileList) },
	contracts.SchemaAuditSearch:            func() any { return new(gen.AuditSearch) },
	contracts.SchemaRevokeCredentialResult: func() any { return new(gen.RevokeCredentialResult) },
	contracts.SchemaMCPTool:                func() any { return new(gen.MCPToolInfo) },
	contracts.SchemaMCPToolList:            func() any { return new(gen.MCPToolList) },
	contracts.SchemaMCPClientConfig:        func() any { return new(gen.MCPClientConfig) },
	contracts.SchemaMCPTestResult:          func() any { return new(gen.MCPTestResult) },
}

func TestEverySchemaCompilesAndHasExamples(t *testing.T) {
	names := contracts.SchemaNames()
	if len(names) != len(typeFor) {
		t.Fatalf("schemas %v; typeFor knows %d", names, len(typeFor))
	}
	for _, name := range names {
		if _, ok := typeFor[name]; !ok {
			t.Errorf("%s has no generated type registered in this test", name)
		}
		dir := exampleDir(name)
		valid, _ := filepath.Glob(filepath.Join(dir, "valid-*.json"))
		if len(valid) == 0 {
			t.Errorf("%s: no valid examples in %s", name, dir)
		}
		if _, err := os.Stat(filepath.Join(dir, "invalid-cases.json")); err != nil {
			t.Errorf("%s: no invalid-cases.json in %s", name, dir)
		}
		// Compiles (an empty document is fine to validate against any schema).
		if err := contracts.Validate(name, map[string]any{}); err != nil {
			var verr *contracts.ValidationError
			if !errors.As(err, &verr) {
				t.Errorf("%s does not compile: %v", name, err)
			}
		}
	}
}

func TestValidExamplesPassAndDecodeIntoGeneratedTypes(t *testing.T) {
	for _, name := range contracts.SchemaNames() {
		files, _ := filepath.Glob(filepath.Join(exampleDir(name), "valid-*.json"))
		for _, f := range files {
			t.Run(filepath.Base(f), func(t *testing.T) {
				data := mustRead(t, f)
				if err := contracts.ValidateJSON(name, data); err != nil {
					t.Fatalf("valid example rejected: %v", err)
				}
				dec := json.NewDecoder(bytes.NewReader(data))
				dec.DisallowUnknownFields()
				if err := dec.Decode(typeFor[name]()); err != nil {
					t.Fatalf("does not decode into the generated type: %v", err)
				}
			})
		}
	}
}

func TestInvalidExamplesFailWithTheirPaths(t *testing.T) {
	type invalidCase struct {
		Description string          `json:"description"`
		ExpectPaths []string        `json:"expectPaths"`
		Document    json.RawMessage `json:"document"`
	}
	for _, name := range contracts.SchemaNames() {
		var cases []invalidCase
		if err := json.Unmarshal(mustRead(t, filepath.Join(exampleDir(name), "invalid-cases.json")), &cases); err != nil {
			t.Fatalf("%s invalid-cases.json: %v", name, err)
		}
		for _, c := range cases {
			t.Run(name+"/"+c.Description, func(t *testing.T) {
				err := contracts.ValidateJSON(name, c.Document)
				var verr *contracts.ValidationError
				if !errors.As(err, &verr) {
					t.Fatalf("want a ValidationError, got %v", err)
				}
				var paths []string
				for _, p := range verr.Problems {
					if p.Message == "" {
						t.Errorf("problem at %q has no message", p.Path)
					}
					paths = append(paths, p.Path)
				}
				for _, want := range c.ExpectPaths {
					if !slices.Contains(paths, want) {
						t.Errorf("no problem reported at %q; got %q (%v)", want, paths, err)
					}
				}
			})
		}
	}
}

func TestValidateJSONRejectsMalformedJSON(t *testing.T) {
	err := contracts.ValidateJSON(contracts.SchemaStatus, []byte(`{"deployment":`))
	var verr *contracts.ValidationError
	if !errors.As(err, &verr) || !strings.Contains(verr.Error(), "not valid JSON") {
		t.Fatalf("want a not-valid-JSON ValidationError, got %v", err)
	}
}

func TestUnknownSchema(t *testing.T) {
	if err := contracts.Validate("nope.v1.json", map[string]any{}); err == nil {
		t.Fatal("want an error for an unknown schema")
	}
}

func TestErrorRegistry(t *testing.T) {
	// The exit codes the M1 wave contract fixes (docs/ROADMAP.md).
	wantExit := map[gen.ErrorCode]int{
		gen.ErrUsageInvalid:       2,
		gen.ErrConfigInvalid:      2,
		gen.ErrDockerUnavailable:  3,
		gen.ErrComposeUnavailable: 3,
		gen.ErrServiceUnhealthy:   4,
		gen.ErrApprovalRequired:   5,
		gen.ErrTimeout:            6,
		gen.ErrInterrupted:        130,
	}
	for code, exit := range wantExit {
		if got := gen.Errors[code].ExitCode; got != exit {
			t.Errorf("%s exits %d, want %d", code, got, exit)
		}
	}
	// Every code is documented, valid against the error schema and uses a documented exit code.
	docs := string(mustRead(t, "errors.md"))
	for code, info := range gen.Errors {
		if _, ok := gen.ExitCodes[info.ExitCode]; !ok {
			t.Errorf("%s uses undocumented exit code %d", code, info.ExitCode)
		}
		if !strings.Contains(docs, "`"+string(code)+"`") {
			t.Errorf("%s is missing from errors.md", code)
		}
		body := gen.ErrorBody{Error: gen.ErrorDetail{Code: string(code), Message: info.Message, Hint: &info.Hint}}
		data, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		if err := contracts.ValidateJSON(contracts.SchemaError, data); err != nil {
			t.Errorf("%s: error body is not valid: %v", code, err)
		}
	}
}

func exampleDir(schema string) string {
	return filepath.Join("examples", strings.TrimSuffix(schema, ".json"))
}

func mustRead(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path) //nolint:gosec // test fixtures
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestOperatorOnlyScopesAreScopes(t *testing.T) {
	if len(contracts.OperatorOnlyScopes) == 0 {
		t.Fatal("approvals:decide must be operator-only")
	}
	for _, s := range contracts.OperatorOnlyScopes {
		if err := contracts.Validate(contracts.SchemaScope, string(s)); err != nil {
			t.Errorf("%s: %v", s, err)
		}
	}
}
