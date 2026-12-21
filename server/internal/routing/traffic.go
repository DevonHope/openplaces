package routing

import (
	"archive/tar"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Traffic writes closures into Valhalla's live traffic file. The router has the file mapped into
// memory, so what is written counts from the next request on. The file is a tar of
// tiles; a tile has a header and then 8 bytes per road piece ("edge"), in the order of the edges'
// ids (valhalla/baldr/traffictile.h).
type Traffic struct {
	f     *os.File
	tiles map[uint64]tile // by level and tile id, the low 25 bits of an edge id
}

type tile struct {
	at    int64 // of the first edge
	edges uint32
}

const (
	tileHeader  = 32
	tileVersion = 3 // the major version of Valhalla
	tileBits    = 25

	// The speed holds for the whole edge (first breakpoint at 255).
	wholeEdge = uint64(255) << 28
)

// Speed is what goes into the file for an edge.
type Speed uint64

const Closed = Speed(wholeEdge) // speed 0

// Slow is a uniform speed in km/h.
func Slow(kmh int) Speed {
	v := uint64(kmh / 2)
	return Speed(v | v<<7 | wholeEdge)
}

// OpenTraffic opens the traffic file of a graph and forgets everything written before.
func (r *Router) OpenTraffic(graph string) (*Traffic, error) {
	if !graphName.MatchString(graph) {
		return nil, ErrUnavailable
	}
	f, err := os.OpenFile(filepath.Join(r.dir, "graphs", graph, "traffic.tar"), os.O_RDWR, 0)
	if err != nil {
		return nil, err
	}
	t := &Traffic{f: f, tiles: map[uint64]tile{}}
	if err := t.index(); err != nil {
		f.Close()
		return nil, fmt.Errorf("traffic file: %w", err)
	}
	return t, nil
}

func (t *Traffic) Close() error { return t.f.Close() }

func (t *Traffic) index() error {
	tr := tar.NewReader(t.f)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		name, ok := strings.CutSuffix(h.Name, ".gph")
		if !ok {
			continue
		}
		at, err := t.f.Seek(0, io.SeekCurrent) // tar reads its headers without looking ahead
		if err != nil {
			return err
		}
		level, rest, _ := strings.Cut(strings.TrimPrefix(name, "./"), "/")
		l, err1 := strconv.ParseUint(level, 10, 3)
		id, err2 := strconv.ParseUint(strings.ReplaceAll(rest, "/", ""), 10, 22)
		head := make([]byte, tileHeader)
		if _, err := t.f.ReadAt(head, at); err != nil || err1 != nil || err2 != nil {
			return errors.New("not a traffic tile: " + h.Name)
		}
		key := l | id<<3
		edges := binary.LittleEndian.Uint32(head[16:])
		if binary.LittleEndian.Uint64(head) != key || binary.LittleEndian.Uint32(head[20:]) != tileVersion || h.Size < tileHeader+8*int64(edges) {
			return errors.New("unexpected layout in " + h.Name)
		}
		if _, err := t.f.WriteAt(make([]byte, 8*int64(edges)), at+tileHeader); err != nil {
			return err
		}
		t.tiles[key] = tile{at + tileHeader, edges}
	}
	if len(t.tiles) == 0 {
		return errors.New("empty")
	}
	return nil
}

// Set writes the speed of one edge; 0 takes it away.
func (t *Traffic) Set(edge uint64, v Speed) error {
	tl, ok := t.tiles[edge&(1<<tileBits-1)]
	i := edge >> tileBits
	if !ok || i >= uint64(tl.edges) {
		return fmt.Errorf("no edge %d", edge)
	}
	var b [8]byte
	binary.LittleEndian.PutUint64(b[:], uint64(v))
	_, err := t.f.WriteAt(b[:], tl.at+8*int64(i))
	return err
}
