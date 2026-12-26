package server

import (
	"encoding/json"
	"fmt"
	"path"
	"sort"
	"strings"

	"github.com/Bankole2000/starpath/packages/contracts"
)

// Bundle makes a tool schema from mcp/tools.v1.json self-contained, as MCP clients need
// it: every schema it references ("../schemas/<name>", and what those reference in turn)
// goes under "$defs" keyed by file name, with its "$id" and "$schema" removed, and every
// "$ref" is rewritten to point there ("#/$defs/<name><fragment>").
func Bundle(raw json.RawMessage) (map[string]any, error) {
	var root map[string]any
	if err := json.Unmarshal(raw, &root); err != nil {
		return nil, err
	}
	defs := map[string]any{}
	var pending []string
	need := func(name string) {
		if _, ok := defs[name]; !ok {
			defs[name] = nil // reserved; filled below
			pending = append(pending, name)
		}
	}
	rewriteAll(root, "", need)
	for len(pending) > 0 {
		name := pending[0]
		pending = pending[1:]
		text, err := contracts.SchemaJSON(name)
		if err != nil {
			return nil, fmt.Errorf("schema %s: %w", name, err)
		}
		var s map[string]any
		if err := json.Unmarshal(text, &s); err != nil {
			return nil, fmt.Errorf("schema %s: %w", name, err)
		}
		delete(s, "$id")
		delete(s, "$schema")
		rewriteAll(s, name, need)
		defs[name] = s
	}
	if len(defs) > 0 {
		existing, _ := root["$defs"].(map[string]any)
		if existing == nil {
			existing = map[string]any{}
		}
		names := make([]string, 0, len(defs))
		for n := range defs {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, n := range names {
			existing[n] = defs[n]
		}
		root["$defs"] = existing
	}
	return root, nil
}

// rewriteAll rewrites every "$ref" under v. owner is the schema file v comes from ("" for
// the manifest's own schema); need is told of every file referenced.
func rewriteAll(v any, owner string, need func(string)) {
	switch n := v.(type) {
	case map[string]any:
		for k, child := range n {
			if ref, ok := child.(string); ok && k == "$ref" {
				n[k] = rewriteRef(ref, owner, need)
				continue
			}
			rewriteAll(child, owner, need)
		}
	case []any:
		for _, child := range n {
			rewriteAll(child, owner, need)
		}
	}
}

func rewriteRef(ref, owner string, need func(string)) string {
	file, frag, _ := strings.Cut(ref, "#")
	if frag != "" {
		frag = "#" + frag
	}
	if file == "" { // within the same document
		if owner == "" {
			return ref
		}
		return defRef(owner) + strings.TrimPrefix(frag, "#")
	}
	name := path.Base(file) // "../schemas/x.v1.json" or "x.v1.json"
	need(name)
	return defRef(name) + strings.TrimPrefix(frag, "#")
}

// defRef points at the bundled copy of a schema file. File names hold no "~" or "/", so
// they need no JSON Pointer escaping.
func defRef(name string) string { return "#/$defs/" + name }
