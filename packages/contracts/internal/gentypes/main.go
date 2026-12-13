// Command gentypes writes gen/types.go from every schema in schemas/ with go-jsonschema
// (pinned as a tool in go.mod). Each schema's root type is named after its "title", so a new
// schema needs no change here. Run through `go generate` (task generate) from the package root.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

const baseURL = "https://github.com/Bankole2000/starpath/packages/contracts/schemas/"

func main() {
	dir := flag.String("schemas", "schemas", "folder of JSON Schemas")
	out := flag.String("out", "gen/types.go", "Go file to write")
	flag.Parse()
	args, err := Args(*dir, *out)
	if err != nil {
		fmt.Fprintln(os.Stderr, "gentypes:", err)
		os.Exit(1)
	}
	cmd := exec.CommandContext(context.Background(), "go", append([]string{"tool", "go-jsonschema"}, args...)...) //nolint:gosec // fixed tool, arguments from our own schema files
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		fmt.Fprintln(os.Stderr, "gentypes:", err)
		os.Exit(1)
	}
}

// Args builds the go-jsonschema arguments for every *.json schema in dir, sorted by name.
func Args(dir, out string) ([]string, error) {
	files, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		return nil, err
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("no schemas in %s", dir)
	}
	sort.Strings(files)
	args := []string{"--package", "gen", "--tags", "json,yaml", "--only-models", "--struct-name-from-title",
		"--capitalization", "ID,URL,SHA256", "--output", out}
	for _, f := range files {
		data, err := os.ReadFile(f) //nolint:gosec // our own schema files
		if err != nil {
			return nil, err
		}
		var head struct {
			ID    string `json:"$id"`
			Title string `json:"title"`
		}
		if err := json.Unmarshal(data, &head); err != nil {
			return nil, fmt.Errorf("%s: %w", f, err)
		}
		name := filepath.Base(f)
		if head.ID != baseURL+name {
			return nil, fmt.Errorf("%s: $id must be %s%s", f, baseURL, name)
		}
		if head.Title == "" || strings.ContainsAny(head.Title, " -.") {
			return nil, fmt.Errorf("%s: title must be a Go type name", f)
		}
		args = append(args, "--schema-root-type", head.ID+"="+head.Title)
	}
	for _, f := range files {
		args = append(args, filepath.ToSlash(f))
	}
	return args, nil
}
