package server

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/Bankole2000/starpath/packages/contracts"
)

// The bundled schemas a client sees accept and refuse the contract's examples exactly as
// the contract's own schemas do, with no reference left outside the document.
func TestBundledSchemasMatchTheContractsExamples(t *testing.T) {
	m, err := contracts.LoadMCPManifest()
	if err != nil {
		t.Fatal(err)
	}
	examples := filepath.Join("..", "..", "..", "..", "packages", "contracts", "examples", "mcp")
	for _, tool := range m.Tools {
		for kind, raw := range map[string]json.RawMessage{"input": tool.InputSchema, "output": tool.OutputSchema} {
			bundled, err := Bundle(raw)
			if err != nil {
				t.Fatalf("%s %s: %v", tool.Name, kind, err)
			}
			text, _ := json.Marshal(bundled)
			if bytes.Contains(text, []byte(`"$ref":"../`)) || bytes.Contains(text, []byte(`"$id"`)) {
				t.Errorf("%s %s: not self-contained", tool.Name, kind)
			}
			doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(text))
			if err != nil {
				t.Fatal(err)
			}
			c := jsonschema.NewCompiler()
			c.DefaultDraft(jsonschema.Draft2020)
			c.AssertFormat()
			if err := c.AddResource("bundled.json", doc); err != nil {
				t.Fatal(err)
			}
			sch, err := c.Compile("bundled.json")
			if err != nil {
				t.Fatalf("%s %s: the bundled schema doesn't compile: %v", tool.Name, kind, err)
			}
			dir := filepath.Join(examples, tool.Name)
			entries, err := os.ReadDir(dir)
			if err != nil {
				t.Fatal(err)
			}
			for _, e := range entries {
				name := e.Name()
				if !strings.HasPrefix(name, kind+"-") {
					continue
				}
				b, err := os.ReadFile(filepath.Join(dir, name))
				if err != nil {
					t.Fatal(err)
				}
				if strings.HasSuffix(name, "invalid-cases.json") {
					var cases []struct {
						Description string          `json:"description"`
						Document    json.RawMessage `json:"document"`
					}
					if err := json.Unmarshal(b, &cases); err != nil {
						t.Fatal(err)
					}
					for _, cs := range cases {
						v, _ := jsonschema.UnmarshalJSON(bytes.NewReader(cs.Document))
						if sch.Validate(v) == nil {
							t.Errorf("%s %s: the bundled schema accepts the invalid case %q", tool.Name, kind, cs.Description)
						}
					}
					continue
				}
				v, _ := jsonschema.UnmarshalJSON(bytes.NewReader(b))
				if err := sch.Validate(v); err != nil {
					t.Errorf("%s %s: the bundled schema refuses %s: %v", tool.Name, kind, name, err)
				}
			}
		}
	}
}
