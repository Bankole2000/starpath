package dataset

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"strings"

	"github.com/paulmach/osm"
	"github.com/paulmach/osm/osmpbf"

	"github.com/Bankole2000/starpath/packages/contracts/gen"
	"github.com/Bankole2000/starpath/packages/core/errs"
)

// Stats is what reading a PBF file found.
type Stats struct {
	Nodes     int `json:"nodes"`
	Ways      int `json:"ways"`
	Relations int `json:"relations"`
	// BBox is [minLon, minLat, maxLon, maxLat] of the nodes; zero when there are none.
	BBox     [4]float64           `json:"bbox"`
	Problems []gen.DatasetProblem `json:"problems"`
}

// Inspector reads a PBF file and counts what it holds. Errors are DATASET_INVALID (or
// TIMEOUT and INTERRUPTED when ctx ends).
type Inspector func(ctx context.Context, path string) (Stats, error)

// Inspect reads the file in this process with paulmach/osm. That decoder panics, in its own
// goroutines where the panic can't be recovered, on some malformed input (for example
// non-dense node groups, or string indexes out of range), so a server process uses
// Isolated, which runs Inspect in a child process, rather than calling it directly.
func Inspect(ctx context.Context, path string) (Stats, error) {
	f, err := os.Open(path) //nolint:gosec // G304: the path is the pipeline's own download or stored file
	if err != nil {
		return Stats{}, errs.Wrap(gen.ErrDatasetInvalid, err)
	}
	defer func() { _ = f.Close() }()

	sc := osmpbf.New(ctx, f, 1)
	defer func() { _ = sc.Close() }()
	s := Stats{Problems: []gen.DatasetProblem{}}
	minLon, minLat := math.Inf(1), math.Inf(1)
	maxLon, maxLat := math.Inf(-1), math.Inf(-1)
	outOfRange := 0
	for sc.Scan() {
		switch o := sc.Object().(type) {
		case *osm.Node:
			s.Nodes++
			if o.Lon < -180 || o.Lon > 180 || o.Lat < -90 || o.Lat > 90 {
				outOfRange++
				continue
			}
			minLon, maxLon = math.Min(minLon, o.Lon), math.Max(maxLon, o.Lon)
			minLat, maxLat = math.Min(minLat, o.Lat), math.Max(maxLat, o.Lat)
		case *osm.Way:
			s.Ways++
		case *osm.Relation:
			s.Relations++
		}
	}
	if err := sc.Err(); err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return Stats{}, errs.From(ctxErr)
		}
		return Stats{}, errs.Wrap(gen.ErrDatasetInvalid, err)
	}
	if s.Nodes > outOfRange {
		s.BBox = [4]float64{minLon, minLat, maxLon, maxLat}
	}
	if outOfRange > 0 {
		s.Problems = append(s.Problems, gen.DatasetProblem{
			Code:    "COORDINATES_OUT_OF_RANGE",
			Message: fmt.Sprintf("%d nodes have coordinates outside WGS 84 bounds", outOfRange),
		})
	}
	return s, nil
}

// Isolated runs `exe args... <path>` (the pipeline's hidden `data inspect` command), which
// calls Inspect and prints Stats as JSON. A crash of the child, or any failure, is
// DATASET_INVALID, so a malformed file can never take the pipeline down with it.
func Isolated(exe string, args ...string) Inspector {
	return func(ctx context.Context, path string) (Stats, error) {
		cmd := exec.CommandContext(ctx, exe, append(append([]string{}, args...), path)...) //nolint:gosec // G204: exe is the pipeline's own executable
		var stdout bytes.Buffer
		stderr := &limitedBuffer{max: 4096}
		cmd.Stdout = &stdout
		cmd.Stderr = stderr
		err := cmd.Run()
		if ctxErr := ctx.Err(); ctxErr != nil {
			return Stats{}, errs.From(ctxErr)
		}
		if err != nil {
			var exit *exec.ExitError
			if !errors.As(err, &exit) {
				return Stats{}, errs.Wrap(gen.ErrInternal, err) // couldn't start the child at all
			}
			reason := strings.TrimSpace(stderr.String())
			return Stats{}, errs.Wrap(gen.ErrDatasetInvalid, fmt.Errorf("inspecting the file failed (exit %d): %s", exit.ExitCode(), firstLine(reason)))
		}
		var s Stats
		if err := json.Unmarshal(stdout.Bytes(), &s); err != nil {
			return Stats{}, errs.Wrap(gen.ErrInternal, fmt.Errorf("unreadable inspect output: %w", err))
		}
		if s.Problems == nil {
			s.Problems = []gen.DatasetProblem{}
		}
		return s, nil
	}
}

// firstLine is the panic message when the child panicked, otherwise its first line.
func firstLine(s string) string {
	if i := strings.Index(s, "panic:"); i >= 0 {
		s = s[i:]
	}
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

// limitedBuffer keeps the first max bytes written to it: a panic's message comes first,
// before its long stack trace.
type limitedBuffer struct {
	buf bytes.Buffer
	max int
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if room := b.max - b.buf.Len(); room > 0 {
		if len(p) > room {
			b.buf.Write(p[:room])
		} else {
			b.buf.Write(p)
		}
	}
	return len(p), nil
}

func (b *limitedBuffer) String() string { return b.buf.String() }

var _ io.Writer = (*limitedBuffer)(nil)
