package cli

import (
	"fmt"
	"io"
	"runtime"
	"runtime/debug"

	"github.com/spf13/cobra"
)

// BuildInfo identifies the binary. Release builds set Version, Commit and Date with
// -ldflags "-X main.version=… -X main.commit=… -X main.date=…" (cmd/starpath).
type BuildInfo struct {
	Version string `json:"version"`
	Commit  string `json:"commit"`
	Date    string `json:"date"`
	Go      string `json:"go"`
	OS      string `json:"os"`
	Arch    string `json:"arch"`
}

// NewBuildInfo fills in what the linker didn't set: "dev" as the version, the VCS revision
// and time Go recorded, and the toolchain and platform.
func NewBuildInfo(version, commit, date string) BuildInfo {
	b := BuildInfo{Version: version, Commit: commit, Date: date, Go: runtime.Version(), OS: runtime.GOOS, Arch: runtime.GOARCH}
	if b.Version == "" {
		b.Version = "dev"
	}
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, s := range info.Settings {
			switch {
			case s.Key == "vcs.revision" && b.Commit == "":
				b.Commit = s.Value
			case s.Key == "vcs.time" && b.Date == "":
				b.Date = s.Value
			}
		}
	}
	return b
}

func newVersionCmd(app *App) *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print the starpath version",
		Args:  noArgs,
		RunE: func(*cobra.Command, []string) error {
			b := app.Env.Build
			return app.Out.Result(b, func(w io.Writer) error {
				line := "starpath " + b.Version
				if b.Commit != "" {
					line += " (" + shortCommit(b.Commit) + ")"
				}
				_, err := fmt.Fprintf(w, "%s %s/%s %s\n", line, b.OS, b.Arch, b.Go)
				return err
			})
		},
	}
}

func shortCommit(c string) string {
	if len(c) > 12 {
		return c[:12]
	}
	return c
}
