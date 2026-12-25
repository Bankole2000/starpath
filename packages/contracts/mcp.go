package contracts

import (
	"bytes"
	"embed"
	"encoding/json"
	"fmt"
	"sync"

	"github.com/Bankole2000/starpath/packages/contracts/gen"
)

// MCPToolsFile is the MCP server contract (mcp/tools.v1.json; docs/ROADMAP.md, M2 wave contract).
const MCPToolsFile = "tools.v1.json"

// MCPBaseURL is the base of the IDs the tool schemas are compiled under, so their
// "../schemas/<name>" references resolve to the schema files (SchemaBaseURL).
const MCPBaseURL = "https://github.com/Bankole2000/starpath/packages/contracts/mcp/"

//go:embed mcp/*.json
var mcpFiles embed.FS

// MCPManifest is the decoded MCP contract: the pinned protocol revision and SDK, and every
// tool, resource and prompt with the scope it needs.
type MCPManifest struct {
	Description      string        `json:"description"`
	ProtocolRevision string        `json:"protocolRevision"`
	SDK              MCPSDK        `json:"sdk"`
	Server           MCPServer     `json:"server"`
	ErrorSchema      string        `json:"errorSchema"`
	Tools            []MCPTool     `json:"tools"`
	Resources        []MCPResource `json:"resources"`
	Prompts          []MCPPrompt   `json:"prompts"`
}

// MCPSDK is the MCP SDK release the server is built with.
type MCPSDK struct {
	Module  string `json:"module"`
	Version string `json:"version"`
}

// MCPServer is the implementation name the server reports when a session starts.
type MCPServer struct {
	Name  string `json:"name"`
	Title string `json:"title"`
}

// MCPTool is one tool. RequiredScope is empty when any authenticated caller may use it.
// The schemas reference "../schemas/<name>"; the server inlines them before sending.
type MCPTool struct {
	Name          string             `json:"name"`
	Title         string             `json:"title"`
	Description   string             `json:"description"`
	RequiredScope gen.Scope          `json:"requiredScope,omitempty"`
	Annotations   MCPToolAnnotations `json:"annotations"`
	InputSchema   json.RawMessage    `json:"inputSchema"`
	OutputSchema  json.RawMessage    `json:"outputSchema"`
}

// MCPToolAnnotations are the MCP tool hints.
type MCPToolAnnotations struct {
	ReadOnlyHint    bool `json:"readOnlyHint"`
	DestructiveHint bool `json:"destructiveHint"`
	IdempotentHint  bool `json:"idempotentHint"`
	OpenWorldHint   bool `json:"openWorldHint"`
}

// MCPResource is one resource. Schema names the schema of JSON resources ("../schemas/<name>").
type MCPResource struct {
	URI           string    `json:"uri"`
	Name          string    `json:"name"`
	Title         string    `json:"title"`
	Description   string    `json:"description"`
	MIMEType      string    `json:"mimeType"`
	RequiredScope gen.Scope `json:"requiredScope,omitempty"`
	Schema        string    `json:"schema,omitempty"`
}

// MCPPrompt is one prompt; Uses lists the tools it guides the model to call.
type MCPPrompt struct {
	Name          string              `json:"name"`
	Title         string              `json:"title"`
	Description   string              `json:"description"`
	RequiredScope gen.Scope           `json:"requiredScope,omitempty"`
	Uses          []string            `json:"uses"`
	Arguments     []MCPPromptArgument `json:"arguments"`
}

// MCPPromptArgument is one argument of a prompt.
type MCPPromptArgument struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Required    bool   `json:"required"`
}

// MCPManifestJSON returns the raw text of mcp/tools.v1.json.
func MCPManifestJSON() ([]byte, error) {
	return mcpFiles.ReadFile("mcp/" + MCPToolsFile)
}

var (
	manifestOnce sync.Once
	manifest     *MCPManifest
	manifestErr  error
)

// LoadMCPManifest decodes mcp/tools.v1.json strictly (unknown fields are an error).
func LoadMCPManifest() (*MCPManifest, error) {
	manifestOnce.Do(func() {
		raw, err := MCPManifestJSON()
		if err != nil {
			manifestErr = err
			return
		}
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields()
		var m MCPManifest
		if err := dec.Decode(&m); err != nil {
			manifestErr = fmt.Errorf("%s: %w", MCPToolsFile, err)
			return
		}
		manifest = &m
	})
	return manifest, manifestErr
}

// Tool returns the named tool.
func (m *MCPManifest) Tool(name string) (MCPTool, bool) {
	for _, t := range m.Tools {
		if t.Name == name {
			return t, true
		}
	}
	return MCPTool{}, false
}

// toolSchemaKey names a tool's input or output schema among the compiled schemas.
func toolSchemaKey(tool, kind string) string { return "mcp/" + tool + "." + kind + ".json" }

// ValidateToolInput checks a tool's arguments against its input schema, like Validate.
func ValidateToolInput(tool string, doc any) error {
	return Validate(toolSchemaKey(tool, "input"), doc)
}

// ValidateToolOutput checks a tool's structured result against its output schema, like Validate.
func ValidateToolOutput(tool string, doc any) error {
	return Validate(toolSchemaKey(tool, "output"), doc)
}
