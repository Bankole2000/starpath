// Command synthgen writes the synthetic dataset (Synthville) into fixtures/synthetic: the
// PBF, its .sha256 checksum file and a README. Run it from the repository root:
//
//	go run ./apps/pipeline/cmd/synthgen -out fixtures/synthetic
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/Bankole2000/starpath/apps/pipeline/internal/synth"
)

func main() {
	out := flag.String("out", "fixtures/synthetic", "folder to write the dataset to")
	flag.Parse()
	if err := write(*out); err != nil {
		fmt.Fprintln(os.Stderr, "synthgen:", err)
		os.Exit(1)
	}
}

func write(dir string) error {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	file := synth.PBF()
	for name, data := range map[string][]byte{
		synth.FileName:             file,
		synth.FileName + ".sha256": []byte(synth.ChecksumFile(file)),
		"README.md":                []byte(synth.Readme(file)),
	} {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil { //nolint:gosec // fixtures are public
			return err
		}
	}
	fmt.Printf("wrote %s (%d bytes, sha256 %s)\n", filepath.Join(dir, synth.FileName), len(file), synth.SHA256(file))
	return nil
}
