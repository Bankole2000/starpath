package app

import (
	"bytes"
	"crypto/md5" //nolint:gosec // G501: the fixture server publishes an .md5 file, as Geofabrik does
	"encoding/hex"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Bankole2000/starpath/apps/pipeline/internal/dataset"
	"github.com/Bankole2000/starpath/apps/pipeline/internal/osmpbf"
	"github.com/Bankole2000/starpath/apps/pipeline/internal/synth"
	"github.com/Bankole2000/starpath/packages/contracts"
)

// fixtureServer is the local HTTP fixture server of TC-008/TC-009 (tests never download
// from the internet). It serves files with Range support; cut[path] requests to a path are
// dropped half way through the body.
type fixtureServer struct {
	mu     sync.Mutex
	files  map[string][]byte
	cut    map[string]int
	ranges []string
}

func newFixtureServer(t *testing.T, files map[string][]byte) (*fixtureServer, string) {
	t.Helper()
	fs := &fixtureServer{files: files, cut: map[string]int{}}
	ts := httptest.NewServer(fs)
	t.Cleanup(ts.Close)
	return fs, ts.URL
}

func (s *fixtureServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	body, ok := s.files[r.URL.Path]
	cut := s.cut[r.URL.Path] > 0
	if cut {
		s.cut[r.URL.Path]--
	}
	s.ranges = append(s.ranges, r.Header.Get("Range"))
	s.mu.Unlock()
	if !ok {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("ETag", fmt.Sprintf(`"%x"`, md5.Sum(body))) //nolint:gosec // G401: an ETag, not security
	if cut {
		w.Header().Set("Content-Length", fmt.Sprint(len(body)))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(body[:len(body)/2])
		w.(http.Flusher).Flush()
		panic(http.ErrAbortHandler) // drop the connection mid-body
	}
	http.ServeContent(w, r, filepath.Base(r.URL.Path), time.Unix(0, 0), bytes.NewReader(body))
}

func sha256File(b []byte) []byte { return []byte(synth.SHA256(b) + "  x.osm.pbf\n") }

func md5File(b []byte) []byte {
	sum := md5.Sum(b) //nolint:gosec // G401: see the import
	return []byte(hex.EncodeToString(sum[:]) + "  x.osm.pbf\n")
}

// migratedEnv is an integration environment with a fresh, migrated database.
func migratedEnv(t *testing.T) map[string]string {
	t.Helper()
	env := integrationEnv(t)
	env["STARPATH_DATABASE_URL"] = freshDatabase(t, env["STARPATH_DATABASE_URL"])
	if r := pipeline(t, env, "migrate", "up"); r.code != 0 {
		t.Fatalf("migrate up: exit %d: %s", r.code, r.stdout)
	}
	return env
}

func versionDoc(t *testing.T, r result) map[string]any {
	t.Helper()
	if r.code != 0 {
		t.Fatalf("exit %d\nstdout %s\nstderr %s", r.code, r.stdout, r.stderr)
	}
	doc := oneDocument(t, r.stdout)
	if err := contracts.Validate(contracts.SchemaDatasetVersion, doc); err != nil {
		t.Fatalf("not a dataset-version.v1.json document: %v\n%s", err, r.stdout)
	}
	return doc.(map[string]any)
}

func listVersions(t *testing.T, env map[string]string) []any {
	t.Helper()
	r := pipeline(t, env, "data", "versions", "--json")
	if r.code != 0 {
		t.Fatalf("versions: exit %d: %s", r.code, r.stdout)
	}
	doc := oneDocument(t, r.stdout)
	if err := contracts.Validate(contracts.SchemaDatasetVersionList, doc); err != nil {
		t.Fatalf("not a dataset-version-list.v1.json document: %v", err)
	}
	return doc.(map[string]any)["versions"].([]any)
}

// storedFiles lists everything under <dataDir>/sources, partial downloads included.
func storedFiles(t *testing.T, dataDir string) []string {
	t.Helper()
	var out []string
	_ = filepath.WalkDir(filepath.Join(dataDir, "sources"), func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			rel, _ := filepath.Rel(dataDir, p)
			out = append(out, filepath.ToSlash(rel))
		}
		return nil
	})
	return out
}

// TC-007: the synthetic dataset imports offline as one version with the fixture's
// checksum and bounding box.
func TestImportSyntheticRecordsTheFixture(t *testing.T) {
	env := migratedEnv(t)
	dv := versionDoc(t, pipeline(t, env, "data", "import", "--synthetic", "--json"))

	committed, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "fixtures", "synthetic", synth.FileName+".sha256"))
	if err != nil {
		t.Fatal(err)
	}
	sha := strings.Fields(string(committed))[0]
	if dv["sha256"] != sha || dv["id"] != "ds_"+sha[:12] {
		t.Fatalf("sha256 %v id %v; the committed fixture's checksum is %s", dv["sha256"], dv["id"], sha)
	}
	if dv["licence"] != synth.Licence || dv["region"] != synth.Region || dv["sourceUrl"] != "synthetic:synthville" {
		t.Fatalf("recorded %v", dv)
	}
	st, err := dataset.Inspect(t.Context(), filepath.Join("..", "..", "..", "..", "fixtures", "synthetic", synth.FileName))
	if err != nil {
		t.Fatal(err)
	}
	for i, v := range dv["bbox"].([]any) {
		if math.Abs(v.(float64)-st.BBox[i]) > 1e-9 {
			t.Fatalf("bbox %v; the committed fixture's is %v", dv["bbox"], st.BBox)
		}
	}
	if got := listVersions(t, env); len(got) != 1 {
		t.Fatalf("%d versions, want 1", len(got))
	}
	if _, err := os.Stat(filepath.Join(env["STARPATH_DATA_DIR"], "sources", dv["id"].(string)+".osm.pbf")); err != nil {
		t.Fatalf("stored file: %v", err)
	}

	again := pipeline(t, env, "data", "import", "--synthetic")
	if again.code != 1 || errorCode(t, oneDocument(t, again.stdout)) != "DATASET_ALREADY_IMPORTED" {
		t.Fatalf("second import: exit %d %s", again.code, again.stdout)
	}
	same := versionDoc(t, pipeline(t, env, "data", "import", "--synthetic", "--if-absent"))
	if same["id"] != dv["id"] || same["importedAt"] != dv["importedAt"] {
		t.Fatalf("--if-absent should print the existing version: %v", same)
	}
	if got := listVersions(t, env); len(got) != 1 {
		t.Fatalf("%d versions after re-imports, want 1", len(got))
	}
}

// TC-008: an import from the local fixture server records every field.
func TestImportFromURLRecordsEveryField(t *testing.T) {
	file := synth.PBF()
	for name, checksum := range map[string][]byte{"sha256": sha256File(file), "md5": md5File(file)} {
		t.Run(name, func(t *testing.T) {
			env := migratedEnv(t)
			_, base := newFixtureServer(t, map[string][]byte{"/town.osm.pbf": file, "/town.osm.pbf.sum": checksum})
			before := time.Now().Add(-time.Minute)
			dv := versionDoc(t, pipeline(t, env, "data", "import",
				"--source-url", base+"/town.osm.pbf", "--checksum-url", base+"/town.osm.pbf.sum", "--region", "testland"))

			d := synth.Data()
			v := dv["validation"].(map[string]any)
			imported, err := time.Parse(time.RFC3339Nano, dv["importedAt"].(string))
			switch {
			case dv["sourceUrl"] != base+"/town.osm.pbf",
				dv["region"] != "testland",
				dv["licence"] != "ODbL-1.0",
				dv["sha256"] != synth.SHA256(file),
				dv["sizeBytes"].(float64) != float64(len(file)),
				v["ok"] != true,
				v["nodes"].(float64) != float64(len(d.Nodes)),
				v["ways"].(float64) != float64(len(d.Ways)),
				v["relations"].(float64) != float64(len(d.Relations)),
				err != nil || imported.Before(before):
				t.Fatalf("recorded %v", dv)
			}
			if files := storedFiles(t, env["STARPATH_DATA_DIR"]); len(files) != 1 || files[0] != "sources/"+dv["id"].(string)+".osm.pbf" {
				t.Fatalf("files under sources: %v", files)
			}
		})
	}
}

func TestImportUsesTheConfiguredSourceByDefault(t *testing.T) {
	env := migratedEnv(t)
	file := synth.PBF()
	_, base := newFixtureServer(t, map[string][]byte{"/a/region-latest.osm.pbf": file, "/a/region-latest.osm.pbf.md5": md5File(file)})
	env["STARPATH_DATASET_SOURCE_URL"] = base + "/a/region-latest.osm.pbf"
	env["STARPATH_DATASET_CHECKSUM_URL"] = base + "/a/region-latest.osm.pbf.md5"
	env["STARPATH_DATASET_LICENCE"] = "ODbL-1.0 (test)"
	dv := versionDoc(t, pipeline(t, env, "data", "import"))
	if dv["region"] != "region-latest" || dv["licence"] != "ODbL-1.0 (test)" {
		t.Fatalf("recorded %v", dv)
	}
}

// TC-008: an interrupted download resumes to the same checksum.
func TestInterruptedDownloadResumes(t *testing.T) {
	env := migratedEnv(t)
	env["STARPATH_DATASET_DOWNLOAD_RETRIES"] = "0"
	file := synth.PBF()
	fs, base := newFixtureServer(t, map[string][]byte{"/town.osm.pbf": file, "/town.osm.pbf.sha256": sha256File(file)})
	fs.cut["/town.osm.pbf"] = 1
	args := []string{"data", "import", "--source-url", base + "/town.osm.pbf", "--checksum-url", base + "/town.osm.pbf.sha256"}

	first := pipeline(t, env, args...)
	if first.code != 1 || errorCode(t, oneDocument(t, first.stdout)) != "DATASET_DOWNLOAD_FAILED" {
		t.Fatalf("first run: exit %d %s", first.code, first.stdout)
	}
	if got := listVersions(t, env); len(got) != 0 {
		t.Fatalf("a failed download recorded %d versions", len(got))
	}
	dv := versionDoc(t, pipeline(t, env, args...))
	if dv["sha256"] != synth.SHA256(file) {
		t.Fatalf("resumed to %v", dv["sha256"])
	}
	want := fmt.Sprintf("bytes=%d-", len(file)/2)
	if !contains(fs.ranges, want) {
		t.Fatalf("no resumed request (Range %s) in %q", want, fs.ranges)
	}
	if files := storedFiles(t, env["STARPATH_DATA_DIR"]); len(files) != 1 {
		t.Fatalf("leftover files: %v", files)
	}
}

// TC-009: a wrong checksum, a truncated file and an empty file fail with their codes and
// leave no row and no file.
func TestFailedImportsLeaveNothingBehind(t *testing.T) {
	file := synth.PBF()
	truncated := file[:len(file)-200]
	var empty bytes.Buffer
	if err := osmpbf.Write(&empty, osmpbf.Data{}); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name     string
		body     []byte
		checksum []byte
		code     string
	}{
		{"wrong checksum", file, sha256File([]byte("another file")), "DATASET_CHECKSUM_MISMATCH"},
		{"wrong md5", file, md5File([]byte("another file")), "DATASET_CHECKSUM_MISMATCH"},
		{"truncated", truncated, sha256File(truncated), "DATASET_INVALID"},
		{"not a pbf", []byte("<html>not found</html>"), sha256File([]byte("<html>not found</html>")), "DATASET_INVALID"},
		{"zero bytes", []byte{}, sha256File([]byte{}), "DATASET_EMPTY"},
		{"no map data", empty.Bytes(), sha256File(empty.Bytes()), "DATASET_EMPTY"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			env := migratedEnv(t)
			_, base := newFixtureServer(t, map[string][]byte{"/f.osm.pbf": c.body, "/f.sum": c.checksum})
			r := pipeline(t, env, "data", "import", "--source-url", base+"/f.osm.pbf", "--checksum-url", base+"/f.sum")
			if r.code != 1 {
				t.Fatalf("exit %d, want 1: %s", r.code, r.stdout)
			}
			if code := errorCode(t, oneDocument(t, r.stdout)); code != c.code {
				t.Fatalf("code %s, want %s", code, c.code)
			}
			if got := listVersions(t, env); len(got) != 0 {
				t.Fatalf("%d versions recorded", len(got))
			}
			if files := storedFiles(t, env["STARPATH_DATA_DIR"]); len(files) != 0 {
				t.Fatalf("files left behind: %v", files)
			}
		})
	}
}

func TestImportUsageErrors(t *testing.T) {
	env := migratedEnv(t)
	for name, args := range map[string][]string{
		"no source":           {"data", "import"},
		"no checksum":         {"data", "import", "--source-url", "https://example.test/x.osm.pbf"},
		"not http":            {"data", "import", "--source-url", "file:///etc/passwd", "--checksum-url", "https://example.test/x.md5"},
		"synthetic and a url": {"data", "import", "--synthetic", "--source-url", "https://example.test/x.osm.pbf"},
	} {
		t.Run(name, func(t *testing.T) {
			r := pipeline(t, env, args...)
			if r.code != 2 || errorCode(t, oneDocument(t, r.stdout)) != "USAGE_INVALID" {
				t.Fatalf("exit %d %s", r.code, r.stdout)
			}
		})
	}
}

func TestUnreachableChecksumIsDownloadFailed(t *testing.T) {
	env := migratedEnv(t)
	_, base := newFixtureServer(t, map[string][]byte{"/f.osm.pbf": synth.PBF()})
	r := pipeline(t, env, "data", "import", "--source-url", base+"/f.osm.pbf", "--checksum-url", base+"/missing.sha256")
	if r.code != 1 || errorCode(t, oneDocument(t, r.stdout)) != "DATASET_DOWNLOAD_FAILED" {
		t.Fatalf("exit %d %s", r.code, r.stdout)
	}
}

// TC-010: versions lists the import; validate passes it, then detects a corrupted stored
// file.
func TestVersionsAndValidate(t *testing.T) {
	env := migratedEnv(t)
	if got := listVersions(t, env); len(got) != 0 {
		t.Fatalf("fresh database lists %d versions", len(got))
	}
	dv := versionDoc(t, pipeline(t, env, "data", "import", "--synthetic"))
	id := dv["id"].(string)
	list := listVersions(t, env)
	if len(list) != 1 || list[0].(map[string]any)["id"] != id {
		t.Fatalf("versions %v", list)
	}

	ok := pipeline(t, env, "data", "validate", id, "--json")
	check := checkDoc(t, ok)
	if ok.code != 0 || check["ok"] != true || check["sha256"] != dv["sha256"] {
		t.Fatalf("validate: exit %d %v", ok.code, check)
	}

	stored := filepath.Join(env["STARPATH_DATA_DIR"], "sources", id+".osm.pbf")
	b, _ := os.ReadFile(stored)
	b[len(b)-10] ^= 0xff
	if err := os.WriteFile(stored, b, 0o600); err != nil {
		t.Fatal(err)
	}
	bad := pipeline(t, env, "data", "validate", id)
	check = checkDoc(t, bad)
	problems := check["validation"].(map[string]any)["problems"].([]any)
	if bad.code != 1 || check["ok"] != false || len(problems) != 1 ||
		problems[0].(map[string]any)["code"] != "DATASET_CHECKSUM_MISMATCH" {
		t.Fatalf("corrupted file: exit %d %v", bad.code, check)
	}

	if err := os.Remove(stored); err != nil {
		t.Fatal(err)
	}
	gone := pipeline(t, env, "data", "validate", id)
	if gone.code != 1 || errorCode(t, oneDocument(t, gone.stdout)) != "DATASET_NOT_FOUND" {
		t.Fatalf("missing file: exit %d %s", gone.code, gone.stdout)
	}
	unknown := pipeline(t, env, "data", "validate", "ds_000000000000")
	if unknown.code != 1 || errorCode(t, oneDocument(t, unknown.stdout)) != "DATASET_NOT_FOUND" {
		t.Fatalf("unknown id: exit %d %s", unknown.code, unknown.stdout)
	}
}

func checkDoc(t *testing.T, r result) map[string]any {
	t.Helper()
	doc := oneDocument(t, r.stdout)
	if err := contracts.Validate(contracts.SchemaDatasetCheck, doc); err != nil {
		t.Fatalf("not a dataset-check.v1.json document: %v\n%s", err, r.stdout)
	}
	return doc.(map[string]any)
}

func TestInspectCommandPrintsStatsWithoutSettings(t *testing.T) {
	p := filepath.Join(t.TempDir(), "s.osm.pbf")
	if err := os.WriteFile(p, synth.PBF(), 0o600); err != nil {
		t.Fatal(err)
	}
	r := pipeline(t, map[string]string{}, "data", "inspect", p)
	if r.code != 0 {
		t.Fatalf("exit %d %s %s", r.code, r.stdout, r.stderr)
	}
	doc := oneDocument(t, r.stdout).(map[string]any)
	if doc["nodes"].(float64) != float64(len(synth.Data().Nodes)) {
		t.Fatalf("stats %v", doc)
	}
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
