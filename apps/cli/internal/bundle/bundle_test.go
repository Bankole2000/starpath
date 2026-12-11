package bundle

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

// The embedded copy must match infra/compose (CI runs this when either changes).
func TestEmbeddedCopyMatchesInfraCompose(t *testing.T) {
	src := filepath.Join("..", "..", "..", "..", "infra", "compose")
	n := 0
	err := fs.WalkDir(Files(), ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		n++
		embedded, _ := fs.ReadFile(Files(), path)
		original, err := os.ReadFile(filepath.Join(src, filepath.FromSlash(path)))
		if err != nil {
			t.Errorf("%s is embedded but not in infra/compose: %v", path, err)
			return nil
		}
		if !bytes.Equal(embedded, bytes.ReplaceAll(original, []byte("\r\n"), []byte("\n"))) {
			t.Errorf("%s differs from infra/compose: run `task generate`", path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"compose.yaml", "starpath.example.yaml", "images/postgis/Dockerfile"} {
		if _, err := fs.Stat(Files(), want); err != nil {
			t.Errorf("%s is not embedded", want)
		}
	}
	if n == 0 {
		t.Fatal("nothing embedded")
	}
}
