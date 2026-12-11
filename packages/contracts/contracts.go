// Package contracts holds Starpath's interface contracts (ADR-009): the JSON Schemas in
// schemas/, the error-code registry in errors.json, and Go types generated from them in
// the gen package. Every interface (CLI, pipeline, and from M2 the REST and MCP servers)
// validates its input and output against these schemas, so they cannot drift apart.
package contracts

import (
	"bytes"
	"embed"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"golang.org/x/text/language"
	"golang.org/x/text/message"
)

// printer renders validation messages in English.
var printer = message.NewPrinter(language.English)

//go:generate go tool go-jsonschema --package gen --tags json,yaml --only-models --struct-name-from-title --capitalization ID,URL,SHA256 --output gen/types.go --schema-root-type https://github.com/Bankole2000/starpath/packages/contracts/schemas/config.v1.json=Config --schema-root-type https://github.com/Bankole2000/starpath/packages/contracts/schemas/error.v1.json=ErrorBody --schema-root-type https://github.com/Bankole2000/starpath/packages/contracts/schemas/status.v1.json=Status --schema-root-type https://github.com/Bankole2000/starpath/packages/contracts/schemas/dataset-version.v1.json=DatasetVersion --schema-root-type https://github.com/Bankole2000/starpath/packages/contracts/schemas/init-result.v1.json=InitResult --schema-root-type https://github.com/Bankole2000/starpath/packages/contracts/schemas/config-validation.v1.json=ConfigValidation --schema-root-type https://github.com/Bankole2000/starpath/packages/contracts/schemas/doctor-report.v1.json=DoctorReport --schema-root-type https://github.com/Bankole2000/starpath/packages/contracts/schemas/migration-result.v1.json=MigrationResult --schema-root-type https://github.com/Bankole2000/starpath/packages/contracts/schemas/dataset-version-list.v1.json=DatasetVersionList --schema-root-type https://github.com/Bankole2000/starpath/packages/contracts/schemas/dataset-check.v1.json=DatasetCheck --schema-root-type https://github.com/Bankole2000/starpath/packages/contracts/schemas/logs.v1.json=Logs --schema-root-type https://github.com/Bankole2000/starpath/packages/contracts/schemas/down-result.v1.json=DownResult schemas/config.v1.json schemas/error.v1.json schemas/status.v1.json schemas/dataset-version.v1.json schemas/init-result.v1.json schemas/config-validation.v1.json schemas/doctor-report.v1.json schemas/migration-result.v1.json schemas/dataset-version-list.v1.json schemas/dataset-check.v1.json schemas/logs.v1.json schemas/down-result.v1.json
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
)

//go:embed schemas/*.json
var schemaFiles embed.FS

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
		compiled = map[string]*jsonschema.Schema{}
		for _, name := range names {
			s, err := c.Compile(SchemaBaseURL + name)
			if err != nil {
				compileErr = fmt.Errorf("%s: %w", name, err)
				return
			}
			compiled[name] = s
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
