// Package bundle holds the deployment bundle (infra/compose) that `starpath init` writes
// into a deployment folder. files/ is a generated copy: never edit it; change infra/compose
// and run `task generate`.
package bundle

import (
	"embed"
	"io/fs"
)

//go:generate go run ./syncbundle -from ../../../../infra/compose -to files

//go:embed files
var embedded embed.FS

// Files is the bundle, rooted at its top folder (compose.yaml, starpath.example.yaml,
// images/...).
func Files() fs.FS {
	sub, err := fs.Sub(embedded, "files")
	if err != nil {
		panic(err) // embedded at build time
	}
	return sub
}
