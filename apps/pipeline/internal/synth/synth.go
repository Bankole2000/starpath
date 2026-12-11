// Package synth generates Synthville, Starpath's synthetic dataset (FT-010): a small,
// fictional town for offline development and tests. It sits in the open ocean near 0°N 0°E,
// so no real place or person's home is in it. Generation is deterministic: the same code
// gives the same file byte for byte, and `pipeline data import --synthetic` imports exactly
// what fixtures/synthetic holds.
//
// What it contains, for routing and geocoding fixtures in later milestones:
//   - a 5 x 5 street grid (about 110 m blocks): five east-west streets, five north-south avenues;
//   - Market Street (primary) and Third Avenue split at their crossing, with a turn
//     restriction there (no left turn from Market Street eastbound into Third Avenue north);
//   - one-way streets: Mill Street (eastbound) and Fourth Avenue (northbound);
//   - a height-limited street: Garden Street, maxheight 3.2 m;
//   - four buildings with full addresses and a main entrance each;
//   - four points of interest with names and addresses, and the town's place node.
package synth

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/Bankole2000/starpath/apps/pipeline/internal/osmpbf"
)

// Dataset facts recorded with the imported version.
const (
	FileName = "synthville.osm.pbf"
	Region   = "synthetic"
	Licence  = "CC0-1.0 (synthetic)"
	Town     = "Synthville"
	Postcode = "00001"
)

const (
	rows, cols = 5, 5
	origin     = 0.002 // degrees: the grid's south-west corner is at (0.002, 0.002)
	step       = 0.001 // degrees between grid lines (about 111 m)
)

var (
	streets = []string{"Harbour Street", "Mill Street", "Market Street", "Garden Street", "Ridge Street"}
	avenues = []string{"First Avenue", "Second Avenue", "Third Avenue", "Fourth Avenue", "Fifth Avenue"}
)

func gridID(r, c int) int64 { return int64(1 + r*cols + c) }

func lat(r int) float64 { return origin + float64(r)*step }
func lon(c int) float64 { return origin + float64(c)*step }

// Data is Synthville's elements.
func Data() osmpbf.Data {
	var d osmpbf.Data
	d.WritingProgram = "starpath synthgen"

	// Grid nodes 1..25.
	for r := range rows {
		for c := range cols {
			d.Nodes = append(d.Nodes, osmpbf.Node{ID: gridID(r, c), Lat: lat(r), Lon: lon(c)})
		}
	}

	// Buildings: four squares inside blocks, each with an address and an entrance on the
	// side facing its street. Node IDs 100+, way IDs 2000+.
	type building struct {
		r, c   int // block's south-west grid corner
		number string
		street string
		north  bool // entrance on the north side (street to the north), else south
	}
	buildings := []building{
		{0, 0, "1", "Mill Street", true},
		{1, 2, "12", "Market Street", true},
		{2, 1, "7", "Market Street", false},
		{3, 3, "21", "Ridge Street", true},
	}
	var buildingWays []osmpbf.Way
	nextNode := int64(100)
	for i, b := range buildings {
		s, w := lat(b.r)+0.0003, lon(b.c)+0.0003 // 0.0004° square inside the block
		n, e := s+0.0004, w+0.0004
		corners := [][2]float64{{s, w}, {s, e}, {n, e}, {n, w}}
		ids := make([]int64, 0, 6)
		for _, p := range corners {
			d.Nodes = append(d.Nodes, osmpbf.Node{ID: nextNode, Lat: p[0], Lon: p[1]})
			ids = append(ids, nextNode)
			nextNode++
		}
		// Entrance in the middle of the side facing the street.
		entranceLat := s
		if b.north {
			entranceLat = n
		}
		entrance := osmpbf.Node{ID: nextNode, Lat: entranceLat, Lon: (w + e) / 2, Tags: osmpbf.Tags{"entrance": "main"}}
		d.Nodes = append(d.Nodes, entrance)
		nextNode++
		// Ring: corners in order with the entrance inserted on its side, closed.
		var ring []int64
		if b.north {
			ring = []int64{ids[0], ids[1], ids[2], entrance.ID, ids[3], ids[0]}
		} else {
			ring = []int64{ids[0], entrance.ID, ids[1], ids[2], ids[3], ids[0]}
		}
		buildingWays = append(buildingWays, osmpbf.Way{ID: int64(2000 + i), Nodes: ring, Tags: osmpbf.Tags{
			"building": "yes", "addr:housenumber": b.number, "addr:street": b.street,
			"addr:city": Town, "addr:postcode": Postcode,
		}})
	}

	// Points of interest (node IDs 200+) and the place node.
	pois := []struct {
		r, c        float64
		tags        osmpbf.Tags
		number, str string
	}{
		{0.5, 1.5, osmpbf.Tags{"amenity": "cafe", "name": "Harbour Cafe"}, "3", "Harbour Street"},
		{2.5, 2.5, osmpbf.Tags{"amenity": "pharmacy", "name": "Synthville Pharmacy"}, "15", "Market Street"},
		{1.5, 3.5, osmpbf.Tags{"shop": "supermarket", "name": "Market Grocer"}, "18", "Market Street"},
		{3.5, 0.5, osmpbf.Tags{"amenity": "fuel", "name": "Ridge Fuel"}, "2", "Ridge Street"},
	}
	for i, p := range pois {
		tags := osmpbf.Tags{"addr:housenumber": p.number, "addr:street": p.str, "addr:city": Town, "addr:postcode": Postcode}
		for k, v := range p.tags {
			tags[k] = v
		}
		d.Nodes = append(d.Nodes, osmpbf.Node{ID: int64(200 + i), Lat: origin + p.r*step, Lon: origin + p.c*step, Tags: tags})
	}
	d.Nodes = append(d.Nodes, osmpbf.Node{ID: 300, Lat: lat(2), Lon: lon(2) + 0.0002, Tags: osmpbf.Tags{"place": "town", "name": Town}})

	// Streets (way IDs 1000+).
	wayID := int64(1000)
	add := func(name string, nodes []int64, extra osmpbf.Tags) int64 {
		tags := osmpbf.Tags{"highway": "residential", "name": name}
		for k, v := range extra {
			tags[k] = v
		}
		d.Ways = append(d.Ways, osmpbf.Way{ID: wayID, Nodes: nodes, Tags: tags})
		wayID++
		return wayID - 1
	}
	row := func(r, from, to int) []int64 {
		var ids []int64
		for c := from; c <= to; c++ {
			ids = append(ids, gridID(r, c))
		}
		return ids
	}
	col := func(c, from, to int) []int64 {
		var ids []int64
		for r := from; r <= to; r++ {
			ids = append(ids, gridID(r, c))
		}
		return ids
	}
	var marketWest, thirdNorth int64
	for r, name := range streets {
		switch name {
		case "Mill Street":
			add(name, row(r, 0, cols-1), osmpbf.Tags{"oneway": "yes"})
		case "Garden Street":
			add(name, row(r, 0, cols-1), osmpbf.Tags{"maxheight": "3.2"})
		case "Market Street":
			primary := osmpbf.Tags{"highway": "primary"}
			marketWest = add(name, row(r, 0, 2), primary)
			add(name, row(r, 2, cols-1), primary)
		default:
			add(name, row(r, 0, cols-1), nil)
		}
	}
	for c, name := range avenues {
		switch name {
		case "Fourth Avenue":
			add(name, col(c, 0, rows-1), osmpbf.Tags{"oneway": "yes"})
		case "Third Avenue":
			add(name, col(c, 0, 2), nil)
			thirdNorth = add(name, col(c, 2, rows-1), nil)
		default:
			add(name, col(c, 0, rows-1), nil)
		}
	}
	d.Ways = append(d.Ways, buildingWays...)

	// Turn restriction at Market Street x Third Avenue.
	d.Relations = []osmpbf.Relation{{
		ID: 5000,
		Members: []osmpbf.Member{
			{Type: osmpbf.MemberWay, ID: marketWest, Role: "from"},
			{Type: osmpbf.MemberNode, ID: gridID(2, 2), Role: "via"},
			{Type: osmpbf.MemberWay, ID: thirdNorth, Role: "to"},
		},
		Tags: osmpbf.Tags{"type": "restriction", "restriction": "no_left_turn"},
	}}
	return d
}

// PBF is Synthville as an OSM PBF file.
func PBF() []byte {
	var buf bytes.Buffer
	if err := osmpbf.Write(&buf, Data()); err != nil {
		panic(err) // the data is fixed; a failure is a bug
	}
	return buf.Bytes()
}

// SHA256 is the hex SHA-256 of a file.
func SHA256(file []byte) string {
	sum := sha256.Sum256(file)
	return hex.EncodeToString(sum[:])
}

// ChecksumFile is the .sha256 file published beside the PBF (sha256sum format).
func ChecksumFile(file []byte) string {
	return SHA256(file) + "  " + FileName + "\n"
}

// Readme describes the fixture folder; the generator writes it with the file.
func Readme(file []byte) string {
	d := Data()
	var b strings.Builder
	b.WriteString("# Synthville: the synthetic dataset\n\n")
	b.WriteString("Written by `go run ./apps/pipeline/cmd/synthgen` (apps/pipeline/internal/synth); never edit these files by hand.\n")
	b.WriteString("`pipeline data import --synthetic` generates the same bytes and imports them offline.\n\n")
	fmt.Fprintf(&b, "- File: `%s`, %d bytes, SHA-256 `%s` (also in `%s.sha256`)\n", FileName, len(file), SHA256(file), FileName)
	fmt.Fprintf(&b, "- Licence: %s. Region: `%s`. Fictional: no real place, name or home.\n", Licence, Region)
	fmt.Fprintf(&b, "- Location: open ocean near 0°N 0°E, bounding box %.4f,%.4f to %.4f,%.4f (lon,lat)\n",
		origin, origin, origin+float64(cols-1)*step, origin+float64(rows-1)*step)
	fmt.Fprintf(&b, "- Elements: %d nodes, %d ways, %d relations\n\n", len(d.Nodes), len(d.Ways), len(d.Relations))
	b.WriteString("## Contents\n\n")
	b.WriteString("| What | Where | For |\n|---|---|---|\n")
	b.WriteString("| 5 x 5 street grid, about 110 m blocks | streets " + strings.Join(streets, ", ") + "; avenues " + strings.Join(avenues, ", ") + " | routing |\n")
	b.WriteString("| One-way streets | Mill Street (eastbound), Fourth Avenue (northbound) | routing |\n")
	b.WriteString("| Height limit | Garden Street, maxheight 3.2 m | truck routing |\n")
	b.WriteString("| Turn restriction | relation 5000: no left turn from Market Street eastbound into Third Avenue north | routing |\n")
	b.WriteString("| Primary road | Market Street, split at Third Avenue | routing |\n")
	b.WriteString("| Buildings with addresses and main entrances | 1 Mill Street, 12 Market Street, 7 Market Street, 21 Ridge Street | geocoding, entrances |\n")
	b.WriteString("| Points of interest | Harbour Cafe, Synthville Pharmacy, Market Grocer, Ridge Fuel | search |\n")
	fmt.Fprintf(&b, "| Place | %s (town) | geocoding |\n", Town)
	fmt.Fprintf(&b, "\nEvery address is in %s, postcode %s.\n", Town, Postcode)
	return b.String()
}
