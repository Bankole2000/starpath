// Package osmpbf writes small OpenStreetMap PBF files (https://wiki.openstreetmap.org/wiki/PBF_Format).
// It exists for the synthetic dataset: paulmach/osm reads PBF but doesn't write it. The
// output is deterministic: no metadata, no timestamps and uncompressed ("raw") blobs, so the
// same input gives the same bytes with every Go version.
package osmpbf

import (
	"encoding/binary"
	"errors"
	"io"
	"math"
	"sort"

	"google.golang.org/protobuf/encoding/protowire"
)

// Tags are an element's key/value pairs; they are written sorted by key.
type Tags map[string]string

// Node is a point.
type Node struct {
	ID       int64
	Lat, Lon float64
	Tags     Tags
}

// Way is an ordered list of node IDs.
type Way struct {
	ID    int64
	Nodes []int64
	Tags  Tags
}

// MemberType is a relation member's element type.
type MemberType int

const (
	MemberNode MemberType = iota
	MemberWay
	MemberRelation
)

// Member is one relation member.
type Member struct {
	Type MemberType
	ID   int64
	Role string
}

// Relation groups elements.
type Relation struct {
	ID      int64
	Members []Member
	Tags    Tags
}

// Data is everything a file holds. Elements are written in the order given; OSM tools
// expect IDs in ascending order within each type.
type Data struct {
	Nodes     []Node
	Ways      []Way
	Relations []Relation
	// WritingProgram is recorded in the header.
	WritingProgram string
}

// Write writes d as a PBF file: one header blob and one data blob. Data without nodes
// (only useful as an "empty extract" test fixture) gets just a header, without a bbox.
func Write(w io.Writer, d Data) error {
	if len(d.Nodes) == 0 {
		if len(d.Ways)+len(d.Relations) > 0 {
			return errors.New("osmpbf: ways and relations need nodes")
		}
		return writeBlob(w, "OSMHeader", header(d))
	}
	if err := writeBlob(w, "OSMHeader", header(d)); err != nil {
		return err
	}
	return writeBlob(w, "OSMData", primitiveBlock(d))
}

// coordinate in units of 100 nanodegrees (granularity 100, offset 0).
func coordinate(deg float64) int64 { return int64(math.Round(deg * 1e7)) }

func header(d Data) []byte {
	minLat, maxLat, minLon, maxLon := math.Inf(1), math.Inf(-1), math.Inf(1), math.Inf(-1)
	for _, n := range d.Nodes {
		minLat, maxLat = math.Min(minLat, n.Lat), math.Max(maxLat, n.Lat)
		minLon, maxLon = math.Min(minLon, n.Lon), math.Max(maxLon, n.Lon)
	}
	var bbox []byte // HeaderBBox, in nanodegrees
	bbox = sint64Field(bbox, 1, coordinate(minLon)*100)
	bbox = sint64Field(bbox, 2, coordinate(maxLon)*100)
	bbox = sint64Field(bbox, 3, coordinate(maxLat)*100)
	bbox = sint64Field(bbox, 4, coordinate(minLat)*100)

	var b []byte // HeaderBlock
	if len(d.Nodes) > 0 {
		b = protowire.AppendTag(b, 1, protowire.BytesType)
		b = protowire.AppendBytes(b, bbox)
	}
	b = protowire.AppendTag(b, 4, protowire.BytesType)
	b = protowire.AppendString(b, "OsmSchema-V0.6")
	b = protowire.AppendTag(b, 4, protowire.BytesType)
	b = protowire.AppendString(b, "DenseNodes")
	if d.WritingProgram != "" {
		b = protowire.AppendTag(b, 16, protowire.BytesType)
		b = protowire.AppendString(b, d.WritingProgram)
	}
	return b
}

// stringTable is the block's string table: index 0 is the empty string, then every key,
// value and role in sorted order.
type stringTable struct {
	index map[string]uint32
	list  []string
}

func newStringTable(d Data) *stringTable {
	set := map[string]bool{}
	add := func(t Tags) {
		for k, v := range t {
			set[k], set[v] = true, true
		}
	}
	for _, n := range d.Nodes {
		add(n.Tags)
	}
	for _, w := range d.Ways {
		add(w.Tags)
	}
	for _, r := range d.Relations {
		add(r.Tags)
		for _, m := range r.Members {
			set[m.Role] = true
		}
	}
	delete(set, "")
	st := &stringTable{index: map[string]uint32{"": 0}, list: []string{""}}
	keys := make([]string, 0, len(set))
	for s := range set {
		keys = append(keys, s)
	}
	sort.Strings(keys)
	for _, s := range keys {
		st.index[s] = uint32(len(st.list)) //nolint:gosec // a synthetic file has few strings
		st.list = append(st.list, s)
	}
	return st
}

func primitiveBlock(d Data) []byte {
	st := newStringTable(d)
	var table []byte
	for _, s := range st.list {
		table = protowire.AppendTag(table, 1, protowire.BytesType)
		table = protowire.AppendString(table, s)
	}

	var b []byte
	b = protowire.AppendTag(b, 1, protowire.BytesType)
	b = protowire.AppendBytes(b, table)

	// One primitive group per element type, as the format requires.
	var nodes, ways, relations []byte
	// Nodes as DenseNodes (field 2): delta-coded IDs and coordinates, and keys_vals with
	// each node's key/value string indexes followed by 0. Readers such as paulmach/osm
	// support only this form, as do the files OSM publishes.
	ids, lats, lons := make([]int64, len(d.Nodes)), make([]int64, len(d.Nodes)), make([]int64, len(d.Nodes))
	var keysVals []byte
	for i, n := range d.Nodes {
		ids[i], lats[i], lons[i] = n.ID, coordinate(n.Lat), coordinate(n.Lon)
		for _, k := range sortedKeys(n.Tags) {
			keysVals = protowire.AppendVarint(keysVals, uint64(st.index[k]))
			keysVals = protowire.AppendVarint(keysVals, uint64(st.index[n.Tags[k]]))
		}
		keysVals = protowire.AppendVarint(keysVals, 0)
	}
	var dense []byte
	dense = packedSint64Deltas(dense, 1, ids)
	dense = packedSint64Deltas(dense, 8, lats)
	dense = packedSint64Deltas(dense, 9, lons)
	dense = packed(dense, 10, keysVals)
	nodes = protowire.AppendTag(nodes, 2, protowire.BytesType)
	nodes = protowire.AppendBytes(nodes, dense)
	for _, w := range d.Ways {
		var m []byte
		m = protowire.AppendTag(m, 1, protowire.VarintType)
		m = protowire.AppendVarint(m, uint64(w.ID)) //nolint:gosec // OSM IDs are positive
		m = tagFields(m, st, w.Tags)
		m = packedSint64Deltas(m, 8, w.Nodes)
		ways = protowire.AppendTag(ways, 3, protowire.BytesType)
		ways = protowire.AppendBytes(ways, m)
	}
	for _, r := range d.Relations {
		var m []byte
		m = protowire.AppendTag(m, 1, protowire.VarintType)
		m = protowire.AppendVarint(m, uint64(r.ID)) //nolint:gosec // OSM IDs are positive
		m = tagFields(m, st, r.Tags)
		var roles, types []byte
		ids := make([]int64, len(r.Members))
		for i, mem := range r.Members {
			roles = protowire.AppendVarint(roles, uint64(st.index[mem.Role]))
			types = protowire.AppendVarint(types, uint64(mem.Type)) //nolint:gosec // 0..2
			ids[i] = mem.ID
		}
		m = packed(m, 8, roles)
		m = packedSint64Deltas(m, 9, ids)
		m = packed(m, 10, types)
		relations = protowire.AppendTag(relations, 4, protowire.BytesType)
		relations = protowire.AppendBytes(relations, m)
	}
	for _, g := range [][]byte{nodes, ways, relations} {
		if len(g) > 0 {
			b = protowire.AppendTag(b, 2, protowire.BytesType)
			b = protowire.AppendBytes(b, g)
		}
	}
	return b
}

func tagFields(m []byte, st *stringTable, tags Tags) []byte {
	if len(tags) == 0 {
		return m
	}
	var ks, vs []byte
	for _, k := range sortedKeys(tags) {
		ks = protowire.AppendVarint(ks, uint64(st.index[k]))
		vs = protowire.AppendVarint(vs, uint64(st.index[tags[k]]))
	}
	m = packed(m, 2, ks)
	return packed(m, 3, vs)
}

func packed(m []byte, field protowire.Number, payload []byte) []byte {
	if len(payload) == 0 {
		return m
	}
	m = protowire.AppendTag(m, field, protowire.BytesType)
	return protowire.AppendBytes(m, payload)
}

func packedSint64Deltas(m []byte, field protowire.Number, values []int64) []byte {
	var p []byte
	var prev int64
	for _, v := range values {
		p = protowire.AppendVarint(p, protowire.EncodeZigZag(v-prev))
		prev = v
	}
	return packed(m, field, p)
}

func sint64Field(m []byte, field protowire.Number, v int64) []byte {
	m = protowire.AppendTag(m, field, protowire.VarintType)
	return protowire.AppendVarint(m, protowire.EncodeZigZag(v))
}

// writeBlob writes the length of the BlobHeader, the BlobHeader and a raw Blob.
func writeBlob(w io.Writer, kind string, data []byte) error {
	var blob []byte
	blob = protowire.AppendTag(blob, 1, protowire.BytesType) // raw
	blob = protowire.AppendBytes(blob, data)
	blob = protowire.AppendTag(blob, 2, protowire.VarintType) // raw_size
	blob = protowire.AppendVarint(blob, uint64(len(data)))

	var hdr []byte
	hdr = protowire.AppendTag(hdr, 1, protowire.BytesType)
	hdr = protowire.AppendString(hdr, kind)
	hdr = protowire.AppendTag(hdr, 3, protowire.VarintType)
	hdr = protowire.AppendVarint(hdr, uint64(len(blob)))

	var size [4]byte
	binary.BigEndian.PutUint32(size[:], uint32(len(hdr))) //nolint:gosec // headers are tiny
	for _, part := range [][]byte{size[:], hdr, blob} {
		if _, err := w.Write(part); err != nil {
			return err
		}
	}
	return nil
}

func sortedKeys(tags Tags) []string {
	keys := make([]string, 0, len(tags))
	for k := range tags {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
