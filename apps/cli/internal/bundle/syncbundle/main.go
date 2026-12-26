// Command syncbundle copies the deployment bundle from infra/compose into the CLI's
// embedded copy (internal/bundle/files), so `starpath init` can write it out. It is run by
// `go generate` (task generate); CI fails when the copy is out of date (task generate:check).
package main

import (
	"bytes"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// The files the CLI embeds: the bundle itself, the configuration example, the template of
// every variable (.env.example, which init writes beside the generated file it documents)
// and the images built on the host.
func included(rel string) bool {
	return rel == "compose.yaml" || rel == "starpath.example.yaml" || rel == ".env.example" ||
		strings.HasPrefix(rel, "images/")
}

func main() {
	from := flag.String("from", "", "the infra/compose folder")
	to := flag.String("to", "", "the folder to write the copy to")
	flag.Parse()
	if err := run(*from, *to); err != nil {
		fmt.Fprintln(os.Stderr, "syncbundle:", err)
		os.Exit(1)
	}
}

func run(from, to string) error {
	if from == "" || to == "" {
		return fmt.Errorf("usage: syncbundle -from <infra/compose> -to <folder>")
	}
	if err := os.RemoveAll(to); err != nil {
		return err
	}
	return filepath.WalkDir(from, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(from, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if !included(rel) {
			return nil
		}
		data, err := os.ReadFile(path) //nolint:gosec // paths come from walking the bundle folder
		if err != nil {
			return err
		}
		// LF everywhere, whatever the checkout does, so the copy is the same on every OS.
		data = bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n"))
		out := filepath.Join(to, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(out), 0o750); err != nil {
			return err
		}
		return os.WriteFile(out, data, 0o600) //nolint:gosec // out is under the -to folder the build passes
	})
}
