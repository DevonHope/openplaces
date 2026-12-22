// Package gtfs turns a GTFS timetable (gtfs.org) into a compact database that answers what
// leaves a stop when, and draws the network as map lines. It reads GTFS-Realtime too.
// It knows nothing about where feeds come from or who looks at them.
package gtfs

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"path"
	"strconv"
	"strings"
	"unicode/utf8"

	"openplaces/internal/csvrows"
)

// Limits keep a broken or hostile file from filling the disk or memory. The largest city
// feeds seen have some ten million stop times.
const (
	MaxZip       = 1 << 30
	maxFile      = 6 << 30 // one table, unpacked
	maxStopTimes = 60_000_000
	maxTrips     = 3_000_000
	maxRows      = 20_000_000 // of any other table
	maxTimeBytes = 600 << 20  // packed stop times held in memory
	maxText      = 300        // characters of a name
)

type archive struct{ files map[string]*zip.File }

func openZip(file string) (*archive, io.Closer, error) {
	z, err := zip.OpenReader(file)
	if err != nil {
		return nil, nil, fmt.Errorf("not a GTFS zip: %w", err)
	}
	a := &archive{map[string]*zip.File{}}
	for _, f := range z.File {
		// Some publishers put the tables in a folder.
		n := strings.ToLower(path.Base(f.Name))
		if old := a.files[n]; old == nil || len(f.Name) < len(old.Name) {
			a.files[n] = f
		}
	}
	for _, n := range []string{"agency.txt", "stops.txt", "routes.txt", "trips.txt", "stop_times.txt"} {
		if a.files[n] == nil {
			z.Close()
			return nil, nil, fmt.Errorf("the zip has no %s, so it is not a GTFS timetable", n)
		}
	}
	return a, z, nil
}

// row is one line of a table; columns are looked up once, before reading.
type row struct {
	rec []string
}

func (r *row) str(col int) string {
	if col < 0 || col >= len(r.rec) {
		return ""
	}
	return strings.TrimSpace(r.rec[col])
}

func (r *row) num(col, def int) int {
	if n, err := strconv.Atoi(r.str(col)); err == nil {
		return n
	}
	return def
}

func (r *row) float(col int) (float64, bool) {
	f, err := strconv.ParseFloat(r.str(col), 64)
	return f, err == nil
}

// text is a name for people.
func (r *row) text(col int) string {
	s := strings.Join(strings.Fields(strings.ToValidUTF8(r.str(col), "")), " ")
	if utf8.RuneCountInString(s) > maxText {
		s = string([]rune(s)[:maxText]) + "…"
	}
	return s
}

// read calls each for every row of a table. A missing table has no rows. prepare gets a
// function that finds columns; -1 is one the table doesn't have.
func (a *archive) read(name string, limit int, prepare func(col func(string) int), each func(*row) error) error {
	f := a.files[name]
	if f == nil {
		return nil
	}
	if f.UncompressedSize64 > maxFile {
		return fmt.Errorf("%s is too large", name)
	}
	in, err := f.Open()
	if err != nil {
		return err
	}
	defer in.Close()
	c := csvrows.New(io.LimitReader(in, maxFile))
	c.ReuseRecord, c.LazyQuotes, c.FieldsPerRecord, c.TrimLeadingSpace = true, true, -1, true
	head, err := c.Read()
	if err == io.EOF {
		return nil
	}
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	cols := map[string]int{}
	for i, h := range head {
		cols[strings.ToLower(strings.TrimSpace(strings.TrimPrefix(h, "\ufeff")))] = i
	}
	prepare(func(n string) int {
		if i, ok := cols[n]; ok {
			return i
		}
		return -1
	})
	var r row
	for n := 0; ; n++ {
		if r.rec, err = c.Read(); err == io.EOF {
			return nil
		}
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		if n >= limit {
			return fmt.Errorf("%s has more than %d rows", name, limit)
		}
		if err := each(&r); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
	}
}

var errTime = errors.New("bad time")

// clock reads H:MM:SS as seconds after midnight; hours go past 24 for trips that began the day before.
func clock(s string) (int32, error) {
	h, rest, ok := strings.Cut(s, ":")
	m, sec, _ := strings.Cut(rest, ":")
	x, err1 := strconv.Atoi(h)
	y, err2 := strconv.Atoi(m)
	z := 0
	var err3 error
	if sec != "" {
		z, err3 = strconv.Atoi(sec)
	}
	if !ok || err1 != nil || err2 != nil || err3 != nil || x < 0 || x > 240 || y < 0 || y > 59 || z < 0 || z > 59 {
		return 0, errTime
	}
	return int32(x*3600 + y*60 + z), nil
}
