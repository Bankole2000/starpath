package dataset

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Bankole2000/starpath/apps/pipeline/internal/osmpbf"
	"github.com/Bankole2000/starpath/apps/pipeline/internal/synth"
	"github.com/Bankole2000/starpath/packages/contracts/gen"
	"github.com/Bankole2000/starpath/packages/core/errs"
)

// TestMain doubles as the child process of the Isolated tests: with
// DATASET_TEST_INSPECT_HELPER set, the test binary behaves like `pipeline data inspect`.
func TestMain(m *testing.M) {
	switch os.Getenv("DATASET_TEST_INSPECT_HELPER") {
	case "":
		os.Exit(m.Run())
	case "inspect":
		st, err := Inspect(context.Background(), os.Args[len(os.Args)-1])
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		_ = json.NewEncoder(os.Stdout).Encode(st)
		os.Exit(0)
	case "panic":
		// What paulmach/osm does with non-dense node groups: a panic in a decoder goroutine,
		// which no recover in the caller can catch.
		done := make(chan struct{})
		go func() { panic("nodes are not supported, currently untested") }()
		<-done
	}
}

func helper(t *testing.T, mode string) Inspector {
	t.Helper()
	t.Setenv("DATASET_TEST_INSPECT_HELPER", mode)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return Isolated(exe, "-test.run=^$")
}

func writeTemp(t *testing.T, name string, b []byte) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, b, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestInspectCountsSynthville(t *testing.T) {
	d := synth.Data()
	st, err := Inspect(context.Background(), writeTemp(t, "s.osm.pbf", synth.PBF()))
	if err != nil {
		t.Fatal(err)
	}
	if st.Nodes != len(d.Nodes) || st.Ways != len(d.Ways) || st.Relations != len(d.Relations) {
		t.Fatalf("counts %d/%d/%d, want %d/%d/%d", st.Nodes, st.Ways, st.Relations, len(d.Nodes), len(d.Ways), len(d.Relations))
	}
	if st.BBox[0] >= st.BBox[2] || st.BBox[1] >= st.BBox[3] || st.BBox[0] < 0 || st.BBox[3] > 0.01 {
		t.Fatalf("bbox %v", st.BBox)
	}
	if len(st.Problems) != 0 {
		t.Fatalf("problems %v", st.Problems)
	}
}

func TestInspectRejectsTruncatedAndGarbageFiles(t *testing.T) {
	file := synth.PBF()
	for name, b := range map[string][]byte{
		"truncated": file[:len(file)/2],
		"garbage":   []byte("this is not a PBF file at all, just text"),
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Inspect(context.Background(), writeTemp(t, "x.osm.pbf", b))
			if !errs.Is(err, gen.ErrDatasetInvalid) {
				t.Fatalf("err %v, want DATASET_INVALID", err)
			}
		})
	}
}

func TestInspectOfAFileWithoutDataCountsNothing(t *testing.T) {
	var buf bytes.Buffer
	if err := osmpbf.Write(&buf, osmpbf.Data{}); err != nil {
		t.Fatal(err)
	}
	st, err := Inspect(context.Background(), writeTemp(t, "e.osm.pbf", buf.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	if st.Nodes+st.Ways+st.Relations != 0 {
		t.Fatalf("counts %+v", st)
	}
}

func TestIsolatedReturnsTheChildsStats(t *testing.T) {
	inspect := helper(t, "inspect")
	st, err := inspect(context.Background(), writeTemp(t, "s.osm.pbf", synth.PBF()))
	if err != nil {
		t.Fatal(err)
	}
	if st.Nodes != len(synth.Data().Nodes) {
		t.Fatalf("nodes %d", st.Nodes)
	}
}

func TestIsolatedTurnsACrashIntoDatasetInvalid(t *testing.T) {
	inspect := helper(t, "panic")
	_, err := inspect(context.Background(), writeTemp(t, "s.osm.pbf", synth.PBF()))
	if !errs.Is(err, gen.ErrDatasetInvalid) {
		t.Fatalf("err %v, want DATASET_INVALID", err)
	}
	if !strings.Contains(errs.From(err).Cause.Error(), "nodes are not supported") {
		t.Errorf("the cause should carry the panic message: %v", errs.From(err).Cause)
	}
}

func TestParseChecksum(t *testing.T) {
	sha := strings.Repeat("ab", 32)
	md := strings.Repeat("CD", 16)
	for in, want := range map[string]Checksum{
		sha + "  monaco-latest.osm.pbf\n": {"sha256", sha},
		md + "  monaco-latest.osm.pbf\n":  {"md5", strings.ToLower(md)},
		sha:                               {"sha256", sha},
	} {
		got, err := ParseChecksum([]byte(in))
		if err != nil || got != want {
			t.Errorf("%q: %v %v", in, got, err)
		}
	}
	for _, bad := range []string{"", "   \n", "xyz  file", strings.Repeat("a", 40)} {
		if _, err := ParseChecksum([]byte(bad)); err == nil {
			t.Errorf("%q: want an error", bad)
		}
	}
}

func TestRedactDropsCredentialsAndQuery(t *testing.T) {
	got := Redact("https://user:secret@example.test/a/b.osm.pbf?token=xyz#f")
	if got != "https://example.test/a/b.osm.pbf" {
		t.Fatalf("got %q", got)
	}
}

// flakyServer serves body with Range support. The first cut requests stop after half the
// body, as a dropped connection does.
type flakyServer struct {
	body   []byte
	etag   string
	mu     sync.Mutex
	cut    int
	ranges []string
}

func (s *flakyServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	cut := s.cut > 0
	if cut {
		s.cut--
	}
	s.ranges = append(s.ranges, r.Header.Get("Range"))
	s.mu.Unlock()
	if s.etag != "" {
		w.Header().Set("ETag", s.etag)
	}
	if cut {
		w.Header().Set("Content-Length", fmt.Sprint(len(s.body)))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(s.body[:len(s.body)/2])
		w.(http.Flusher).Flush()
		panic(http.ErrAbortHandler) // drop the connection mid-body
	}
	http.ServeContent(w, r, "f.osm.pbf", time.Unix(0, 0), bytes.NewReader(s.body))
}

func TestFetchResumesAcrossRuns(t *testing.T) {
	srv := &flakyServer{body: synth.PBF(), etag: `"v1"`, cut: 1}
	ts := httptest.NewServer(srv)
	defer ts.Close()
	part := filepath.Join(t.TempDir(), "x.part")
	d := Downloader{Retries: 0}

	err := d.Fetch(context.Background(), ts.URL+"/f.osm.pbf", part)
	if !errs.Is(err, gen.ErrDatasetDownloadFailed) {
		t.Fatalf("first run: %v, want DATASET_DOWNLOAD_FAILED", err)
	}
	if fi, err := os.Stat(part); err != nil || fi.Size() != int64(len(srv.body)/2) {
		t.Fatalf("the partial file should be kept: %v %v", fi, err)
	}
	if err := d.Fetch(context.Background(), ts.URL+"/f.osm.pbf", part); err != nil {
		t.Fatalf("second run: %v", err)
	}
	got, _ := os.ReadFile(part)
	if !bytes.Equal(got, srv.body) {
		t.Fatal("resumed file differs from the source")
	}
	if want := fmt.Sprintf("bytes=%d-", len(srv.body)/2); srv.ranges[1] != want {
		t.Fatalf("second request Range %q, want %q", srv.ranges[1], want)
	}
}

func TestFetchRetriesWithinOneRun(t *testing.T) {
	srv := &flakyServer{body: synth.PBF(), etag: `"v1"`, cut: 2}
	ts := httptest.NewServer(srv)
	defer ts.Close()
	part := filepath.Join(t.TempDir(), "x.part")
	d := Downloader{Retries: 2}
	if err := d.Fetch(context.Background(), ts.URL+"/f.osm.pbf", part); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(part)
	if !bytes.Equal(got, srv.body) {
		t.Fatal("file differs from the source")
	}
}

func TestFetchRestartsWhenTheRemoteFileChanged(t *testing.T) {
	srv := &flakyServer{body: synth.PBF(), etag: `"v1"`, cut: 1}
	ts := httptest.NewServer(srv)
	defer ts.Close()
	part := filepath.Join(t.TempDir(), "x.part")
	d := Downloader{}
	_ = d.Fetch(context.Background(), ts.URL+"/f.osm.pbf", part)

	srv.body = append([]byte("new "), srv.body...) // a new extract was published
	srv.etag = `"v2"`
	if err := d.Fetch(context.Background(), ts.URL+"/f.osm.pbf", part); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(part)
	if !bytes.Equal(got, srv.body) {
		t.Fatal("a changed remote file must be downloaded again from the start, not spliced")
	}
}

func TestFetchDoesNotRetryAClientError(t *testing.T) {
	calls := 0
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		http.NotFound(w, nil)
	}))
	defer ts.Close()
	d := Downloader{Retries: 3}
	err := d.Fetch(context.Background(), ts.URL+"/missing.osm.pbf", filepath.Join(t.TempDir(), "x.part"))
	if !errs.Is(err, gen.ErrDatasetDownloadFailed) || calls != 1 {
		t.Fatalf("err %v after %d calls; want DATASET_DOWNLOAD_FAILED after 1", err, calls)
	}
}
