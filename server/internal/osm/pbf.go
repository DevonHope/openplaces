// Package osm reads places out of OpenStreetMap extracts (.osm.pbf), names their
// categories, and decides which of them are the same as places we already know.
// It knows nothing about the database.
//
// This file is a small reader for the PBF format
// (https://wiki.openstreetmap.org/wiki/PBF_Format): only what the import needs,
// so no protobuf or cgo dependency.
package osm

import (
	"bufio"
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"slices"
	"sync"
	"time"

	"openplaces/internal/wire"
)

const (
	maxBlobHeader = 64 << 10 // limits set by the format
	maxBlob       = 32 << 20
)

var errFormat = errors.New("not a valid .osm.pbf file")

// ---------------------------------------------------------------- lists
func sints(b []byte) []int64 { // delta coded
	n := 0
	for _, c := range b {
		if c < 0x80 {
			n++
		}
	}
	out := make([]int64, 0, n)
	p := wire.Packed{B: b}
	for last := int64(0); p.More(); {
		last += p.Sint()
		out = append(out, last)
	}
	return out
}

func uints(b []byte) []uint64 {
	var out []uint64
	for p := (wire.Packed{B: b}); p.More(); {
		out = append(out, p.Uint())
	}
	return out
}

// ---------------------------------------------------------------- objects

type object struct {
	id     int64
	tags   map[string]string // nil when no tag is of interest
	edited int64             // unix time
}

type node struct {
	object
	lat, lon float64
}

type way struct {
	object
	refs []int64
}

type member struct {
	kind byte // 'n', 'w' or 'r'
	id   int64
	role string
}

type relation struct {
	object
	members []member
}

const (
	readNodes = 1 << iota
	readWays
	readRelations
)

// block is one decoded part of the file, about 8000 objects.
type block struct {
	nodes     []node
	ways      []way
	relations []relation
}

// Header is what an extract says about itself.
type Header struct {
	Time time.Time // state of the OSM data; zero when unknown
	Box  *Box      // nil when unknown
}

// scan reads the file and calls f with each block, from several goroutines at
// once. Objects carry tags only when one of their keys is in keys.
func scan(path string, what int, keys map[string]bool, f func(*block)) (Header, error) {
	var head Header
	file, err := os.Open(path)
	if err != nil {
		return head, err
	}
	defer file.Close()
	in := bufio.NewReaderSize(file, 1<<20)

	workers := min(runtime.GOMAXPROCS(0), 8)
	blobs := make(chan []byte, workers)
	var wg sync.WaitGroup
	var once sync.Once
	var failed error
	stop := make(chan struct{})
	fail := func(err error) { once.Do(func() { failed = err; close(stop) }) }
	for range workers {
		wg.Go(func() {
			for b := range blobs {
				raw, err := inflate(b)
				if err != nil {
					fail(err)
					return
				}
				bl, err := decode(raw, what, keys)
				if err != nil {
					fail(err)
					return
				}
				f(bl)
			}
		})
	}
	err = func() error {
		defer close(blobs)
		for first := true; ; first = false {
			kind, blob, err := readBlob(in)
			if err == io.EOF && !first {
				return nil
			}
			if err != nil {
				return fmt.Errorf("%w (%v)", errFormat, err)
			}
			switch kind {
			case "OSMHeader":
				raw, err := inflate(blob)
				if err != nil {
					return err
				}
				if head, err = decodeHeader(raw); err != nil {
					return err
				}
			case "OSMData":
				select {
				case blobs <- blob:
				case <-stop:
					return nil
				}
			}
		}
	}()
	wg.Wait()
	return head, errors.Join(err, failed)
}

// ExtractBox is the area an extract says it covers.
func ExtractBox(path string) (Box, error) {
	f, err := os.Open(path)
	if err != nil {
		return Box{}, err
	}
	defer f.Close()
	kind, blob, err := readBlob(f)
	if err != nil || kind != "OSMHeader" {
		return Box{}, errFormat
	}
	raw, err := inflate(blob)
	if err != nil {
		return Box{}, err
	}
	h, err := decodeHeader(raw)
	if err == nil && h.Box == nil {
		err = errors.New("the extract does not say what area it covers; use -bbox or -area")
	}
	if err != nil {
		return Box{}, err
	}
	return *h.Box, nil
}

func readBlob(in io.Reader) (kind string, blob []byte, err error) {
	var n [4]byte
	if _, err := io.ReadFull(in, n[:]); err != nil {
		return "", nil, err // io.EOF exactly at the end of the file
	}
	size := binary.BigEndian.Uint32(n[:])
	if size > maxBlobHeader {
		return "", nil, errors.New("header too large")
	}
	b := make([]byte, size)
	if _, err := io.ReadFull(in, b); err != nil {
		return "", nil, io.ErrUnexpectedEOF
	}
	length := uint64(0)
	m := wire.Message{B: b}
	for m.Next() {
		switch m.Num {
		case 1:
			kind = string(m.Sub)
		case 3:
			length = m.Val
		}
	}
	if m.Err != nil || length > maxBlob {
		return "", nil, errors.New("bad block header")
	}
	blob = make([]byte, length)
	if _, err := io.ReadFull(in, blob); err != nil {
		return "", nil, io.ErrUnexpectedEOF
	}
	return kind, blob, nil
}

func inflate(blob []byte) ([]byte, error) {
	m := wire.Message{B: blob}
	size := uint64(0)
	var packed []byte
	for m.Next() {
		switch m.Num {
		case 1:
			return m.Sub, nil
		case 2:
			size = m.Val
		case 3:
			packed = m.Sub
		}
	}
	if m.Err != nil || packed == nil || size > maxBlob {
		return nil, fmt.Errorf("%w (unknown compression)", errFormat)
	}
	z, err := zlib.NewReader(bytes.NewReader(packed))
	if err != nil {
		return nil, err
	}
	out := make([]byte, size)
	if _, err := io.ReadFull(z, out); err != nil {
		return nil, err
	}
	// Reading on to the end makes zlib verify its checksum.
	if n, err := z.Read(make([]byte, 1)); n != 0 || err != io.EOF {
		return nil, fmt.Errorf("%w (damaged block)", errFormat)
	}
	return out, nil
}

func decodeHeader(b []byte) (Header, error) {
	var h Header
	m := wire.Message{B: b}
	for m.Next() {
		switch m.Num {
		case 1:
			var v [5]float64
			x := wire.Message{B: m.Sub}
			for x.Next() {
				if x.Num >= 1 && x.Num <= 4 {
					v[x.Num] = float64(wire.Zigzag(x.Val)) / 1e9
				}
			}
			h.Box = &Box{MinLon: v[1], MaxLon: v[2], MaxLat: v[3], MinLat: v[4]}
		case 4:
			if f := string(m.Sub); f != "OsmSchema-V0.6" && f != "DenseNodes" {
				return h, fmt.Errorf("the extract needs %q, which this reader does not support", f)
			}
		case 32:
			h.Time = time.Unix(int64(m.Val), 0).UTC()
		}
	}
	return h, m.Err
}

type decoder struct {
	strings  [][]byte
	wanted   []bool // is this string one of the keys?
	gran     int64
	dateGran int64
	lat0     int64
	lon0     int64
	out      block
}

func decode(b []byte, what int, keys map[string]bool) (*block, error) {
	d := decoder{gran: 100, dateGran: 1000}
	var groups [][]byte
	m := wire.Message{B: b}
	for m.Next() {
		switch m.Num {
		case 1:
			s := wire.Message{B: m.Sub}
			for s.Next() {
				d.strings = append(d.strings, s.Sub)
				d.wanted = append(d.wanted, keys[string(s.Sub)])
			}
			if s.Err != nil {
				return nil, s.Err
			}
		case 2:
			groups = append(groups, m.Sub)
		case 17:
			d.gran = int64(m.Val)
		case 18:
			d.dateGran = int64(m.Val)
		case 19:
			d.lat0 = int64(m.Val)
		case 20:
			d.lon0 = int64(m.Val)
		}
	}
	if m.Err != nil {
		return nil, m.Err
	}
	for _, g := range groups {
		m := wire.Message{B: g}
		for m.Next() {
			var err error
			switch {
			case m.Num == 1 && what&readNodes != 0:
				err = d.node(m.Sub)
			case m.Num == 2 && what&readNodes != 0:
				err = d.dense(m.Sub)
			case m.Num == 3 && what&readWays != 0:
				err = d.way(m.Sub)
			case m.Num == 4 && what&readRelations != 0:
				err = d.relation(m.Sub)
			}
			if err != nil {
				return nil, err
			}
		}
		if m.Err != nil {
			return nil, m.Err
		}
	}
	return &d.out, nil
}

func (d *decoder) str(i uint64) string {
	if i >= uint64(len(d.strings)) {
		return ""
	}
	return string(d.strings[i])
}

func (d *decoder) tags(keys, vals []uint64) map[string]string {
	if len(keys) != len(vals) {
		return nil
	}
	for _, k := range keys {
		if k < uint64(len(d.wanted)) && d.wanted[k] {
			out := make(map[string]string, len(keys))
			for i := range keys {
				out[d.str(keys[i])] = d.str(vals[i])
			}
			return out
		}
	}
	return nil
}

func (d *decoder) coord(offset, v int64) float64 { return float64(offset+d.gran*v) / 1e9 }

func (d *decoder) info(b []byte) int64 {
	m := wire.Message{B: b}
	for m.Next() {
		if m.Num == 2 {
			return int64(m.Val) * d.dateGran / 1000
		}
	}
	return 0
}

// common reads the fields all objects share.
func (d *decoder) common(b []byte, other func(*wire.Message)) (object, error) {
	var o object
	var keys, vals []uint64
	m := wire.Message{B: b}
	for m.Next() {
		switch m.Num {
		case 1:
			o.id = int64(m.Val)
		case 2:
			keys = uints(m.Sub)
		case 3:
			vals = uints(m.Sub)
		case 4:
			o.edited = d.info(m.Sub)
		default:
			other(&m)
		}
	}
	o.tags = d.tags(keys, vals)
	return o, m.Err
}

func (d *decoder) node(b []byte) error {
	var n node
	var err error
	n.object, err = d.common(b, func(m *wire.Message) {
		switch m.Num {
		case 8:
			n.lat = d.coord(d.lat0, wire.Zigzag(m.Val))
		case 9:
			n.lon = d.coord(d.lon0, wire.Zigzag(m.Val))
		}
	})
	n.id = wire.Zigzag(uint64(n.id)) // nodes alone store their id zigzag coded
	d.out.nodes = append(d.out.nodes, n)
	return err
}

func (d *decoder) dense(b []byte) error {
	var ids, lats, lons, times []int64
	var kv wire.Packed
	m := wire.Message{B: b}
	for m.Next() {
		switch m.Num {
		case 1:
			ids = sints(m.Sub)
		case 5:
			i := wire.Message{B: m.Sub}
			for i.Next() {
				if i.Num == 2 {
					times = sints(i.Sub)
				}
			}
		case 8:
			lats = sints(m.Sub)
		case 9:
			lons = sints(m.Sub)
		case 10:
			kv = wire.Packed{B: m.Sub}
		}
	}
	if m.Err != nil || len(lats) != len(ids) || len(lons) != len(ids) {
		return errFormat
	}
	d.out.nodes = slices.Grow(d.out.nodes, len(ids))
	var keys, vals []uint64
	for i, id := range ids {
		n := node{object: object{id: id}, lat: d.coord(d.lat0, lats[i]), lon: d.coord(d.lon0, lons[i])}
		if i < len(times) {
			n.edited = times[i] * d.dateGran / 1000
		}
		keys, vals = keys[:0], vals[:0]
		for kv.More() {
			k := kv.Uint()
			if k == 0 {
				break
			}
			keys, vals = append(keys, k), append(vals, kv.Uint())
		}
		if len(keys) > 0 {
			n.tags = d.tags(keys, vals)
		}
		d.out.nodes = append(d.out.nodes, n)
	}
	return nil
}

func (d *decoder) way(b []byte) error {
	var w way
	var err error
	w.object, err = d.common(b, func(m *wire.Message) {
		if m.Num == 8 {
			w.refs = sints(m.Sub)
		}
	})
	d.out.ways = append(d.out.ways, w)
	return err
}

func (d *decoder) relation(b []byte) error {
	var r relation
	var roles, kinds []uint64
	var ids []int64
	var err error
	r.object, err = d.common(b, func(m *wire.Message) {
		switch m.Num {
		case 8:
			roles = uints(m.Sub)
		case 9:
			ids = sints(m.Sub)
		case 10:
			kinds = uints(m.Sub)
		}
	})
	if err != nil || len(roles) != len(ids) || len(kinds) != len(ids) {
		return errFormat
	}
	if r.tags == nil {
		return nil // relations are only read for their tags
	}
	for i, id := range ids {
		if kinds[i] <= 2 {
			r.members = append(r.members, member{"nwr"[kinds[i]], id, d.str(roles[i])})
		}
	}
	d.out.relations = append(d.out.relations, r)
	return nil
}
