package synth

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paulmach/osm"
	"github.com/paulmach/osm/osmpbf"
)

var fixtures = filepath.Join("..", "..", "..", "..", "fixtures", "synthetic")

// Re-running the generator reproduces the committed file byte for byte (TASK-008).
func TestGeneratorReproducesTheCommittedFixture(t *testing.T) {
	file := PBF()
	for name, want := range map[string][]byte{
		FileName:             file,
		FileName + ".sha256": []byte(ChecksumFile(file)),
		"README.md":          []byte(Readme(file)),
	} {
		got, err := os.ReadFile(filepath.Join(fixtures, name))
		if err != nil {
			t.Fatalf("%v (run go run ./apps/pipeline/cmd/synthgen from the repository root)", err)
		}
		if name != FileName { // text files may have been checked out with CRLF
			got = bytes.ReplaceAll(got, []byte("\r\n"), []byte("\n"))
		}
		if !bytes.Equal(got, want) {
			t.Errorf("fixtures/synthetic/%s differs from the generator's output: run go run ./apps/pipeline/cmd/synthgen", name)
		}
	}
	if !bytes.Equal(PBF(), file) {
		t.Fatal("two runs gave different bytes")
	}
}

// The file reads back with paulmach/osm (what the pipeline validates with) and holds what
// the README promises.
func TestFileReadsBackWithTheExpectedContent(t *testing.T) {
	file := PBF()
	sc := osmpbf.New(context.Background(), bytes.NewReader(file), 1)
	defer func() { _ = sc.Close() }()

	header, err := sc.Header()
	if err != nil {
		t.Fatal(err)
	}
	if header.Bounds == nil || header.Bounds.MinLat < 0.0019 || header.Bounds.MaxLon > 0.0071 {
		t.Fatalf("header bounds %+v", header.Bounds)
	}

	counts := map[osm.Type]int{}
	var oneway, maxheight, entrances, addresses int
	var restriction *osm.Relation
	for sc.Scan() {
		o := sc.Object()
		counts[o.ObjectID().Type()]++
		var tags osm.Tags
		switch v := o.(type) {
		case *osm.Node:
			tags = v.Tags
			if v.Lat < 0 || v.Lat > 0.01 || v.Lon < 0 || v.Lon > 0.01 {
				t.Errorf("node %d outside Synthville: %f,%f", v.ID, v.Lat, v.Lon)
			}
		case *osm.Way:
			tags = v.Tags
			if len(v.Nodes) < 2 {
				t.Errorf("way %d has %d nodes", v.ID, len(v.Nodes))
			}
		case *osm.Relation:
			tags = v.Tags
			restriction = v
		}
		if tags.Find("oneway") == "yes" {
			oneway++
		}
		if tags.Find("maxheight") != "" {
			maxheight++
		}
		if tags.Find("entrance") == "main" {
			entrances++
		}
		if tags.Find("addr:housenumber") != "" {
			addresses++
			if tags.Find("addr:city") != Town {
				t.Errorf("address without the town: %v", tags)
			}
		}
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	d := Data()
	if counts[osm.TypeNode] != len(d.Nodes) || counts[osm.TypeWay] != len(d.Ways) || counts[osm.TypeRelation] != 1 {
		t.Fatalf("counts %v", counts)
	}
	if oneway != 2 || maxheight != 1 || entrances != 4 || addresses != 8 {
		t.Fatalf("oneway %d, maxheight %d, entrances %d, addresses %d", oneway, maxheight, entrances, addresses)
	}
	if restriction.Tags.Find("restriction") != "no_left_turn" || len(restriction.Members) != 3 ||
		restriction.Members[1].Type != osm.TypeNode || restriction.Members[1].Role != "via" {
		t.Fatalf("restriction %+v", restriction)
	}
}

func TestReadmeNamesTheChecksumAndLicence(t *testing.T) {
	file := PBF()
	r := Readme(file)
	for _, want := range []string{SHA256(file), Licence, "Synthville"} {
		if !strings.Contains(r, want) {
			t.Errorf("README lacks %q", want)
		}
	}
}
