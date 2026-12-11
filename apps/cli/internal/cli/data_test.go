package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Bankole2000/starpath/packages/contracts"
	"github.com/Bankole2000/starpath/packages/contracts/gen"
)

// testdata/pipeline holds documents recorded from the real pipeline (`pipeline data … --json`
// against a scratch database, importing Synthville and a local garbage file).
func recorded(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "pipeline", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// The CLI decodes every recorded pipeline output with the generated contract types, and each
// one is valid against its schema (contract test).
func TestRecordedPipelineOutputsMatchTheContracts(t *testing.T) {
	cases := map[string]struct {
		schema string
		into   any
	}{
		"data-import-synthetic.json":         {contracts.SchemaDatasetVersion, &gen.DatasetVersion{}},
		"data-import-if-absent.json":         {contracts.SchemaDatasetVersion, &gen.DatasetVersion{}},
		"data-versions-empty.json":           {contracts.SchemaDatasetVersionList, &gen.DatasetVersionList{}},
		"data-versions-one.json":             {contracts.SchemaDatasetVersionList, &gen.DatasetVersionList{}},
		"data-validate-ok.json":              {contracts.SchemaDatasetCheck, &gen.DatasetCheck{}},
		"data-validate-mismatch.json":        {contracts.SchemaDatasetCheck, &gen.DatasetCheck{}},
		"data-import-already.json":           {contracts.SchemaError, &gen.ErrorBody{}},
		"data-import-checksum-mismatch.json": {contracts.SchemaError, &gen.ErrorBody{}},
		"data-import-invalid.json":           {contracts.SchemaError, &gen.ErrorBody{}},
		"data-validate-not-found.json":       {contracts.SchemaError, &gen.ErrorBody{}},
	}
	files, _ := filepath.Glob(filepath.Join("testdata", "pipeline", "*.json"))
	if len(files) != len(cases) {
		t.Fatalf("%d recordings, %d cases: give every recording a case", len(files), len(cases))
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			raw := recorded(t, name)
			if err := decodeStrict([]byte(raw), c.into); err != nil {
				t.Fatalf("decode into %T: %v", c.into, err)
			}
			var doc any
			if err := json.Unmarshal([]byte(raw), &doc); err != nil {
				t.Fatal(err)
			}
			if err := contracts.Validate(c.schema, doc); err != nil {
				t.Fatalf("not a %s document: %v", c.schema, err)
			}
		})
	}
}

func dataDocker(jobs map[string]fakeJob) *fakeDocker {
	d := healthyDocker()
	for k, v := range jobs {
		d.pipeline[k] = v
	}
	return d
}

// pipelineArgs is the pipeline command line of the docker compose run call.
func pipelineArgs(t *testing.T, d *fakeDocker) []string {
	t.Helper()
	runs := d.called("run")
	if len(runs) != 1 {
		t.Fatalf("want one pipeline run, got %v", d.calls)
	}
	r := runs[0]
	if !slices.Contains(r, "--rm") {
		t.Fatalf("pipeline job without --rm: %v", r)
	}
	return r[slices.Index(r, "pipeline")+1:]
}

func sameJSON(t *testing.T, got, want string) {
	t.Helper()
	var g, w any
	if err := json.Unmarshal([]byte(got), &g); err != nil {
		t.Fatalf("stdout is not JSON: %v\n%s", err, got)
	}
	_ = json.Unmarshal([]byte(want), &w)
	if !reflect.DeepEqual(g, w) {
		t.Fatalf("stdout is not the pipeline's document unchanged:\n%s\nwant\n%s", got, want)
	}
}

// TC-007 (through the CLI): the synthetic import's dataset version is relayed unchanged.
func TestDataImportSyntheticRelaysTheVersion(t *testing.T) {
	cfg := newDeployment(t)
	want := recorded(t, "data-import-synthetic.json")
	docker := dataDocker(map[string]fakeJob{"data import": {stdout: want}})
	r := lifecycle(t, docker, "data", "import", "--synthetic", "--json", "--non-interactive", "--config", cfg)
	if r.code != 0 {
		t.Fatalf("exit %d\n%s%s", r.code, r.stdout, r.stderr)
	}
	sameJSON(t, r.stdout, want)
	if got := pipelineArgs(t, docker); !slices.Equal(got, []string{"data", "import", "--synthetic", "--json"}) {
		t.Fatalf("pipeline args %v", got)
	}
}

func TestDataImportPrintsASummary(t *testing.T) {
	cfg := newDeployment(t)
	docker := dataDocker(map[string]fakeJob{"data import": {stdout: recorded(t, "data-import-synthetic.json")}})
	r := lifecycle(t, docker, "data", "import", "--synthetic", "--config", cfg)
	if r.code != 0 {
		t.Fatalf("exit %d %s", r.code, r.stderr)
	}
	for _, s := range []string{"Dataset version ds_4d13759092f5", "synthetic:synthville", "50 nodes, 16 ways, 1 relations",
		"0.002, 0.002 to 0.006, 0.006", "1.4 KiB", "CC0-1.0 (synthetic)"} {
		if !strings.Contains(r.stdout, s) {
			t.Errorf("summary lacks %q:\n%s", s, r.stdout)
		}
	}
	if !strings.Contains(r.stderr, "Importing the synthetic dataset") {
		t.Errorf("no progress on stderr: %q", r.stderr)
	}
}

// TC-008 and TC-009 (through the CLI): the pipeline's error body is relayed with its code
// and details, and the pipeline's progress shows on stderr.
func TestDataImportFailuresRelayThePipelinesError(t *testing.T) {
	for _, c := range []struct{ name, recording, code, stderr string }{
		{"checksum mismatch", "data-import-checksum-mismatch.json", "DATASET_CHECKSUM_MISMATCH", ""},
		{"invalid file", "data-import-invalid.json", "DATASET_INVALID", recorded(t, "data-import-invalid.stderr")},
		{"already imported", "data-import-already.json", "DATASET_ALREADY_IMPORTED", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			cfg := newDeployment(t)
			docker := dataDocker(map[string]fakeJob{"data import": {stdout: recorded(t, c.recording), stderr: c.stderr, exit: 1}})
			r := lifecycle(t, docker, "data", "import", "--source-url", "https://example.test/x.osm.pbf",
				"--checksum-url", "https://example.test/x.osm.pbf.md5", "--json", "--config", cfg)
			if r.code != 1 {
				t.Fatalf("exit %d", r.code)
			}
			if got := errorCodeOf(t, r); got != c.code {
				t.Fatalf("code %s", got)
			}
			sameJSON(t, r.stdout, recorded(t, c.recording))
			if c.stderr != "" && !strings.Contains(r.stderr, "downloading dataset") {
				t.Errorf("pipeline progress not on stderr: %q", r.stderr)
			}
			if strings.Contains(r.stderr, `"level"`) {
				t.Errorf("raw log lines on stderr without --verbose: %q", r.stderr)
			}
		})
	}
}

func TestDataImportIfAbsentIsPassedOn(t *testing.T) {
	cfg := newDeployment(t)
	docker := dataDocker(map[string]fakeJob{"data import": {stdout: recorded(t, "data-import-if-absent.json")}})
	r := lifecycle(t, docker, "data", "import", "--synthetic", "--if-absent", "--json", "--config", cfg)
	if r.code != 0 {
		t.Fatalf("exit %d %s", r.code, r.stdout)
	}
	if got := pipelineArgs(t, docker); !slices.Equal(got, []string{"data", "import", "--if-absent", "--synthetic", "--json"}) {
		t.Fatalf("pipeline args %v", got)
	}
}

// The configured dataset is the default; flags override it, and a configured checksum is
// never paired with a source URL given on the command line.
func TestImportArgsUseTheConfiguredDataset(t *testing.T) {
	src, sum, region := "https://example.test/lagos.osm.pbf", "https://example.test/lagos.osm.pbf.md5", "lagos"
	ds := &gen.ConfigDataset{SourceURL: &src, ChecksumURL: &sum, Region: &region, Licence: "ODbL-1.0"}
	cases := []struct {
		f    importFlags
		want []string
	}{
		{importFlags{}, []string{"--source-url", src, "--checksum-url", sum, "--region", "lagos", "--licence", "ODbL-1.0"}},
		{importFlags{sourceURL: "https://example.test/other.osm.pbf"},
			[]string{"--source-url", "https://example.test/other.osm.pbf", "--region", "lagos", "--licence", "ODbL-1.0"}},
		{importFlags{region: "x", licence: "CC0-1.0", checksumURL: "https://example.test/y.sha256"},
			[]string{"--source-url", src, "--checksum-url", "https://example.test/y.sha256", "--region", "x", "--licence", "CC0-1.0"}},
		{importFlags{synthetic: true}, []string{"--synthetic"}},
	}
	for _, c := range cases {
		if got := importArgs(c.f, ds)[2:]; !slices.Equal(got, c.want) {
			t.Errorf("%+v: got %v, want %v", c.f, got, c.want)
		}
	}
	if got := importArgs(importFlags{}, nil); len(got) != 2 {
		t.Errorf("no configuration: %v", got)
	}
}

// TC-010 (through the CLI): versions lists the version, validate passes, then reports the
// checksum mismatch with the check as the document and exit 1.
func TestDataVersionsAndValidate(t *testing.T) {
	cfg := newDeployment(t)
	versions := recorded(t, "data-versions-one.json")
	docker := dataDocker(map[string]fakeJob{
		"data versions": {stdout: versions},
		"data validate": {stdout: recorded(t, "data-validate-ok.json")},
	})
	r := lifecycle(t, docker, "data", "versions", "--json", "--config", cfg)
	if r.code != 0 {
		t.Fatalf("versions: exit %d", r.code)
	}
	sameJSON(t, r.stdout, versions)

	human := lifecycle(t, docker, "data", "versions", "--config", cfg)
	if !strings.Contains(human.stdout, "ds_4d13759092f5") || !strings.Contains(human.stdout, "REGION") {
		t.Fatalf("versions table:\n%s", human.stdout)
	}

	ok := lifecycle(t, docker, "data", "validate", "ds_4d13759092f5", "--config", cfg)
	if ok.code != 0 || !strings.Contains(ok.stdout, "ds_4d13759092f5: ok") {
		t.Fatalf("validate: exit %d\n%s", ok.code, ok.stdout)
	}

	mismatch := recorded(t, "data-validate-mismatch.json")
	docker.pipeline["data validate"] = fakeJob{stdout: mismatch, exit: 1}
	bad := lifecycle(t, docker, "data", "validate", "ds_4d13759092f5", "--json", "--config", cfg)
	if bad.code != 1 {
		t.Fatalf("mismatch: exit %d", bad.code)
	}
	sameJSON(t, bad.stdout, mismatch)
	if !strings.Contains(bad.stderr, "DATASET_CHECKSUM_MISMATCH") {
		t.Fatalf("stderr %q", bad.stderr)
	}

	badHuman := lifecycle(t, docker, "data", "validate", "ds_4d13759092f5", "--config", cfg)
	if !strings.Contains(badHuman.stdout, "failed") || !strings.Contains(badHuman.stdout, "DATASET_CHECKSUM_MISMATCH:") {
		t.Fatalf("human mismatch:\n%s", badHuman.stdout)
	}
}

func TestDataValidateUnknownVersion(t *testing.T) {
	cfg := newDeployment(t)
	docker := dataDocker(map[string]fakeJob{"data validate": {stdout: recorded(t, "data-validate-not-found.json"), exit: 1}})
	r := lifecycle(t, docker, "data", "validate", "ds_000000000000", "--json", "--config", cfg)
	if r.code != 1 || errorCodeOf(t, r) != "DATASET_NOT_FOUND" {
		t.Fatalf("exit %d %s", r.code, r.stdout)
	}
}

func TestDataVersionsWhenNoneAreImported(t *testing.T) {
	cfg := newDeployment(t)
	docker := dataDocker(map[string]fakeJob{"data versions": {stdout: recorded(t, "data-versions-empty.json")}})
	r := lifecycle(t, docker, "data", "versions", "--config", cfg)
	if r.code != 0 || !strings.Contains(r.stdout, "No dataset versions yet") {
		t.Fatalf("exit %d %s", r.code, r.stdout)
	}
}

func TestDataUsageErrors(t *testing.T) {
	cfg := newDeployment(t)
	for _, args := range [][]string{
		{"data", "import", "--synthetic", "--source-url", "https://example.test/x.osm.pbf"},
		{"data", "import", "--dry-run"},
		{"data", "validate"},
		{"data", "validate", "a", "b"},
	} {
		docker := healthyDocker()
		r := lifecycle(t, docker, append(args, "--json", "--config", cfg)...)
		if r.code != 2 || errorCodeOf(t, r) != "USAGE_INVALID" {
			t.Errorf("%v: exit %d %s", args, r.code, r.stdout)
		}
		if len(docker.calls) != 0 {
			t.Errorf("%v ran docker: %v", args, docker.calls)
		}
	}
}

func TestDataCommandsReportDockerStopped(t *testing.T) {
	cfg := newDeployment(t)
	docker := healthyDocker()
	docker.down = true
	r := lifecycle(t, docker, "data", "versions", "--json", "--config", cfg)
	if r.code != 3 || errorCodeOf(t, r) != "DOCKER_UNAVAILABLE" {
		t.Fatalf("exit %d %s", r.code, r.stdout)
	}
}
