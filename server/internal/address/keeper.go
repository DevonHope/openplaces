package address

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	"openplaces/internal/fetch"
	"openplaces/internal/osm"
)

// In the data folder, addresses/<id>.list.gz holds what is needed of each source,
// sources.json where they come from, and addresses.db what searches use.

// ValidID keeps ids usable as file names.
var ValidID = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,39}$`)

const (
	maxFile     = 12 << 30
	downloadMax = 4 * time.Hour
)

// Source is one address list.
type Source struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Credit string `json:"credit"`
	URL    string `json:"url"`  // the licence, or a page about it
	From   string `json:"from"` // file, or address of one
	OSM    bool   `json:"osm"`  // an OpenStreetMap extract, else an address list
	Layout Layout `json:"layout"`

	ETag       string    `json:"etag"`
	Modified   string    `json:"modified"`
	ImportedAt time.Time `json:"importedAt"`
	Records    int       `json:"records"`
}

// Keeper imports and refreshes address lists. It works next to a running server.
type Keeper struct {
	Dir   string // the data folder's addresses
	Fetch *fetch.Fetcher
	Log   func(format string, args ...any)
}

func (k *Keeper) list(id string) string { return filepath.Join(k.Dir, id+".list.gz") }
func (k *Keeper) file() string          { return filepath.Join(k.Dir, "sources.json") }

// Sources lists what was added.
func (k *Keeper) Sources() ([]Source, error) {
	b, err := os.ReadFile(k.file())
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Source
	return out, json.Unmarshal(b, &out)
}

func (k *Keeper) save(list []Source) error {
	b, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	return errors.Join(os.WriteFile(k.file()+".part", b, 0o644), os.Rename(k.file()+".part", k.file()))
}

// Lock keeps two commands from working at the same time. It waits for the other one, which
// may be the server's own monthly refresh.
func (k *Keeper) Lock(ctx context.Context) (func(), error) {
	if err := os.MkdirAll(k.Dir, 0o755); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(k.Dir, "lock"), os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, err
	}
	for told := false; ; told = true {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			break
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) {
			f.Close()
			return nil, err
		}
		if !told {
			k.Log("waiting for another addresses command to finish")
		}
		select {
		case <-time.After(time.Second):
		case <-ctx.Done():
			f.Close()
			return nil, ctx.Err()
		}
	}
	// What a command that was killed left behind.
	for _, p := range []string{"download-*", "build-*", "*.part"} {
		old, _ := filepath.Glob(filepath.Join(k.Dir, p))
		for _, o := range old {
			os.RemoveAll(o)
		}
	}
	return func() { f.Close() }, nil
}

// Add puts s in, or replaces the source with its id, and builds.
func (k *Keeper) Add(ctx context.Context, s Source) error {
	list, err := k.Sources()
	if err != nil {
		return err
	}
	if _, err := k.update(ctx, &s, true); err != nil {
		return err
	}
	if i := slices.IndexFunc(list, func(o Source) bool { return o.ID == s.ID }); i >= 0 {
		list[i] = s
	} else {
		list = append(list, s)
	}
	return k.build(ctx, list)
}

// Remove takes a source out.
func (k *Keeper) Remove(ctx context.Context, id string) error {
	list, err := k.Sources()
	if err != nil {
		return err
	}
	n := len(list)
	if list = slices.DeleteFunc(list, func(s Source) bool { return s.ID == id }); len(list) == n {
		return fmt.Errorf("there is no %q; see addresses list", id)
	}
	if err := k.build(ctx, list); err != nil {
		return err
	}
	return os.Remove(k.list(id))
}

// Refresh fetches what changed. One source's trouble doesn't stop the others.
func (k *Keeper) Refresh(ctx context.Context, force bool) error {
	list, err := k.Sources()
	if err != nil {
		return err
	}
	if len(list) == 0 {
		return errors.New("nothing to refresh; start with addresses add")
	}
	changed := force
	var failed []error
	for i := range list {
		did, err := k.update(ctx, &list[i], force)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			k.Log("%s: %v; what was there stays", list[i].ID, err)
			failed = append(failed, fmt.Errorf("%s: %w", list[i].ID, err))
		}
		changed = changed || did
	}
	if changed {
		failed = append(failed, k.build(ctx, list))
	}
	return errors.Join(failed...)
}

// update makes a source's list anew if it changed. s is only touched on success.
func (k *Keeper) update(ctx context.Context, s *Source, force bool) (bool, error) {
	next := *s
	start := time.Now()
	path := s.From
	if strings.Contains(s.From, "://") {
		tmp, err := k.download(ctx, &next, force)
		if err != nil {
			return false, fmt.Errorf("download: %w", err)
		}
		if tmp == "" {
			k.Log("%s: not changed", s.ID)
			return false, nil
		}
		defer os.Remove(tmp)
		path = tmp
	} else {
		info, err := os.Stat(path)
		if err != nil {
			return false, err
		}
		next.Modified = info.ModTime().UTC().Format(http.TimeFormat)
		if !force && next.Modified == s.Modified {
			k.Log("%s: not changed", s.ID)
			return false, nil
		}
	}
	k.Log("%s: reading", s.ID)
	part := k.list(s.ID) + ".part"
	defer os.Remove(part)
	w, err := newRecordWriter(part)
	if err != nil {
		return false, err
	}
	var last Record
	emit := func(r *Record) {
		// A register has a row for each unit; one per building is enough.
		if *r != last {
			w.put(r)
			last = *r
		}
	}
	rows := 0
	if s.OSM {
		err = readOSM(path, s.Layout, emit)
		rows = w.n
	} else {
		rows, err = readList(ctx, path, s.Layout, emit)
	}
	if err = errors.Join(err, w.close()); err != nil {
		return false, err
	}
	if w.n == 0 {
		return false, errors.New("no addresses in it")
	}
	if w.n < s.Records/2 {
		return false, fmt.Errorf("only %d addresses where there were %d; it looks incomplete. If that is right, remove the source and add it again", w.n, s.Records)
	}
	if err := os.Rename(part, k.list(s.ID)); err != nil {
		return false, err
	}
	next.Records, next.ImportedAt = w.n, time.Now().UTC().Truncate(time.Second)
	*s = next
	k.Log("%s: %d rows, %d kept, in %s", s.ID, rows, w.n, time.Since(start).Round(time.Second))
	return true, ctx.Err()
}

func readOSM(path string, l Layout, emit func(*Record)) error {
	var box *osm.Box
	if b := l.Box; b != nil {
		box = &osm.Box{MinLon: b[0], MinLat: b[1], MaxLon: b[2], MaxLat: b[3]}
	}
	return osm.ReadStreets(path, box, osm.StreetData{
		Address: func(a osm.Address) {
			city := tidyCity(a.City)
			for _, n := range parseNumbers(a.Number) {
				emit(&Record{Number: n, Street: a.Street, Locality: city, City: city, Postcode: tidyPostcode(a.Postcode), Lat: a.Lat, Lon: a.Lon})
			}
		},
		Street: func(name string, lat, lon float64) { emit(&Record{kind: isStreet, Street: name, Lat: lat, Lon: lon}) },
		Crossing: func(a, b string, lat, lon float64) {
			emit(&Record{kind: isCrossing, Street: a, Street2: b, Lat: lat, Lon: lon})
		},
		Place: func(name, kind string, lat, lon float64) {
			emit(&Record{kind: isPlace, Street: name, Locality: kind, Lat: lat, Lon: lon})
		},
	})
}

func (k *Keeper) download(ctx context.Context, s *Source, force bool) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, downloadMax)
	defer cancel()
	head := map[string]string{}
	if !force {
		head = map[string]string{"If-None-Match": s.ETag, "If-Modified-Since": s.Modified}
	}
	res, err := k.Fetch.Request(ctx, s.From, head)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	etag, modified := res.Header.Get("ETag"), res.Header.Get("Last-Modified")
	if res.StatusCode == http.StatusNotModified || !force && (etag != "" && etag == s.ETag || modified != "" && modified == s.Modified) {
		return "", nil
	}
	if res.ContentLength > maxFile {
		return "", errors.New("the file is too large")
	}
	f, err := os.CreateTemp(k.Dir, "download-")
	if err != nil {
		return "", err
	}
	k.Log("%s: downloading (%d MB)", s.ID, max(res.ContentLength, 0)>>20)
	n, err := io.Copy(f, io.LimitReader(res.Body, maxFile+1))
	if err == nil && (n > maxFile || res.ContentLength >= 0 && n != res.ContentLength) {
		err = errors.New("the download has the wrong size")
	}
	if err = errors.Join(err, f.Close()); err != nil {
		os.Remove(f.Name())
		return "", err
	}
	s.ETag, s.Modified = etag, modified
	return f.Name(), nil
}

// build makes the file for searches from all lists and puts it in place of the old one.
func (k *Keeper) build(ctx context.Context, list []Source) error {
	final := filepath.Join(k.Dir, fileName)
	if len(list) == 0 {
		if err := os.Remove(final); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return k.save(list)
	}
	start := time.Now()
	k.Log("putting the lists together")
	// The more local a list, the better it is kept; OpenStreetMap fills the gaps.
	order := slices.Clone(list)
	slices.SortStableFunc(order, func(a, b Source) int {
		if a.OSM != b.OSM {
			if a.OSM {
				return 1
			}
			return -1
		}
		return cmp.Compare(a.Records, b.Records)
	})
	var in []BuildSource
	for _, s := range order {
		in = append(in, BuildSource{k.list(s.ID), s.Name, s.Credit, s.URL, s.OSM})
	}
	part := final + ".part"
	os.Remove(part)
	defer os.Remove(part)
	b, err := Build(ctx, part, k.Dir, in)
	if err != nil {
		return err
	}
	if err := os.Rename(part, final); err != nil {
		return err
	}
	if err := k.save(list); err != nil {
		return err
	}
	info, err := os.Stat(final)
	if err != nil {
		return err
	}
	k.Log("%d addresses on %d streets, %d crossings, %d postcodes, %d MB, in %s", b.Houses, b.Streets, b.Crossings, b.Postcodes, info.Size()>>20, time.Since(start).Round(time.Second))
	return nil
}

// Coverage is how many addresses a municipality has.
type Coverage struct {
	City, Region string
	Houses       int
}

// Covered lists the municipalities, the largest first, and what each source contributed.
func (k *Keeper) Covered(ctx context.Context) ([]Coverage, []Credit, error) {
	path := filepath.Join(k.Dir, fileName)
	if _, err := os.Stat(path); err != nil {
		return nil, nil, err
	}
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro&immutable=1")
	if err != nil {
		return nil, nil, err
	}
	defer db.Close()
	rows, err := db.QueryContext(ctx, `SELECT city, region, sum(houses) n FROM areas WHERE kind='' GROUP BY city, region HAVING n > 0 ORDER BY n DESC`)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	var out []Coverage
	for rows.Next() {
		var c Coverage
		if err := rows.Scan(&c.City, &c.Region, &c.Houses); err != nil {
			return nil, nil, err
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	var from []Credit
	more, err := db.QueryContext(ctx, `SELECT name, credit, url, houses FROM sources ORDER BY id`)
	if err != nil {
		return nil, nil, err
	}
	defer more.Close()
	for more.Next() {
		var c Credit
		if err := more.Scan(&c.Name, &c.Credit, &c.URL, &c.Houses); err != nil {
			return nil, nil, err
		}
		from = append(from, c)
	}
	return out, from, more.Err()
}
