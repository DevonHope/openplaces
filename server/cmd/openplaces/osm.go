package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"openplaces/internal/collect"
	"openplaces/internal/lock"
	"openplaces/internal/osm"
	"openplaces/internal/store"
)

const (
	maxExtract  = 8 << 30 // bytes; larger than most countries
	maxDownload = 4 * time.Hour
	maxOwnBox   = 3.0 // degrees; a larger extract needs -bbox or -area

	unfinished = "download-*.part" // in data/osm, where the owner may keep extracts too
)

// osmImport reads OpenStreetMap places and bike lanes for one area, and remembers it for osm-refresh.
func osmImport(args []string) error {
	fs := flag.NewFlagSet("osm-import", flag.ExitOnError)
	name := fs.String("name", "", "a name for the area")
	extract := fs.String("extract", "", "https address or file of an .osm.pbf extract")
	bbox := fs.String("bbox", "", "minLon,minLat,maxLon,maxLat (default: everything in the extract)")
	outline := fs.String("area", "", "GeoJSON file with a Polygon or MultiPolygon, instead of -bbox")
	fs.Parse(args)
	if *name == "" || *extract == "" || (*bbox != "" && *outline != "") {
		return errors.New("usage: openplaces osm-import -name NAME -extract URL|FILE [-bbox W,S,E,N | -area FILE.geojson]")
	}
	a := store.OSMArea{Name: *name, Extract: *extract}
	switch {
	case *bbox != "":
		var v [4]float64
		parts := strings.Split(*bbox, ",")
		for i := range v {
			var err error
			if len(parts) != 4 {
				err = errors.New("four numbers needed")
			} else {
				v[i], err = strconv.ParseFloat(strings.TrimSpace(parts[i]), 64)
			}
			if err != nil {
				return fmt.Errorf("-bbox: %w", err)
			}
		}
		a.Area.Box = osm.Box{MinLon: v[0], MinLat: v[1], MaxLon: v[2], MaxLat: v[3]}
		if v[0] >= v[2] || v[1] >= v[3] || v[0] < -180 || v[1] < -90 || v[2] > 180 || v[3] > 90 {
			return errors.New("-bbox must be minLon,minLat,maxLon,maxLat")
		}
	case *outline != "":
		b, err := os.ReadFile(*outline)
		if err != nil {
			return err
		}
		if a.Area.Outline, err = collect.ParseOutline(b); err != nil {
			return err
		}
		a.Area.Box = osm.Box{MinLon: 180, MinLat: 90, MaxLon: -180, MaxLat: -90}
		for _, r := range a.Area.Outline {
			for _, p := range r {
				a.Area.Box = osm.Box{MinLon: min(a.Area.Box.MinLon, p[0]), MinLat: min(a.Area.Box.MinLat, p[1]), MaxLon: max(a.Area.Box.MaxLon, p[0]), MaxLat: max(a.Area.Box.MaxLat, p[1])}
			}
		}
	}
	return osmUpdate(func(context.Context, *store.Store) ([]store.OSMArea, error) { return []store.OSMArea{a}, nil })
}

// osmRefresh brings every imported area up to date.
func osmRefresh() error {
	return osmUpdate(func(ctx context.Context, st *store.Store) ([]store.OSMArea, error) {
		areas, err := st.OSMAreas(ctx)
		if err == nil && len(areas) == 0 {
			err = errors.New("nothing to refresh; start with osm-import")
		}
		return areas, err
	})
}

// osmUpdate imports the areas that list returns, sorted by extract, so that each is downloaded once.
// Only one such command works at a time, so list is called when it is this one's turn.
func osmUpdate(list func(context.Context, *store.Store) ([]store.OSMArea, error)) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return withStore(func(st *store.Store) error {
		dir := filepath.Join(dataDir(), "osm")
		unlock, err := lock.Folder(ctx, dir, func() { log.Print("waiting for another OpenStreetMap import to finish") })
		if err != nil {
			return err
		}
		defer unlock()
		lock.Clean(dir, unfinished)
		areas, err := list(ctx, st)
		if err != nil {
			return err
		}
		var failed []error
		for i := 0; i < len(areas) && ctx.Err() == nil; {
			n := i + 1
			for n < len(areas) && areas[n].Extract == areas[i].Extract {
				n++
			}
			failed = append(failed, osmExtract(ctx, st, dir, areas[i:n]))
			i = n
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.Join(failed...)
	})
}

// osmExtract imports the areas of one extract. One area's trouble doesn't keep the others from being refreshed.
func osmExtract(ctx context.Context, st *store.Store, dir string, areas []store.OSMArea) error {
	path, modified := areas[0].Extract, ""
	if strings.Contains(path, "://") {
		known := areas[0].Modified // nothing to do when no area has seen anything older
		for _, a := range areas {
			if a.Modified != known || a.LanesAt.IsZero() {
				known = ""
			}
		}
		var err error
		if path, modified, err = download(ctx, areas[0].Extract, dir, known); err != nil {
			err = fmt.Errorf("%s: download the extract: %w", areas[0].Name, err)
			log.Printf("%v; what was there stays", err)
			return err
		}
		if path == "" {
			log.Print("the extract has not changed; nothing to do")
			return nil
		}
		defer os.Remove(path) // the next refresh needs a newer one anyway
	}
	var failed []error
	for _, a := range areas {
		if err := osmArea(ctx, st, a, path, modified); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			err = fmt.Errorf("%s: %w", a.Name, err)
			log.Printf("%v; what was there stays", err)
			failed = append(failed, err)
		}
	}
	return errors.Join(failed...)
}

func osmArea(ctx context.Context, st *store.Store, a store.OSMArea, path, modified string) error {
	start := time.Now()
	if a.Area.Box == (osm.Box{}) {
		box, err := osm.ExtractBox(path)
		if err != nil {
			return err
		}
		if box.MaxLon-box.MinLon > maxOwnBox || box.MaxLat-box.MinLat > maxOwnBox {
			return errors.New("this extract covers a large area; say which part you want with -bbox or -area")
		}
		a.Area.Box = box
	}
	log.Printf("%s: reading the extract", a.Name)
	features, lanes, head, err := osm.Read(path, a.Area)
	if err != nil {
		return err
	}
	if a.Modified != "" && a.Modified == modified {
		// The places are from this very extract; only the bike lanes were never read.
		return bikeLanes(ctx, st, a.Name, lanes)
	}
	a.Modified = modified
	if !head.Time.IsZero() {
		a.DataAt = head.Time.Format(time.RFC3339)
	}
	log.Printf("%s: %d places, read in %s; matching", a.Name, len(features), time.Since(start).Round(time.Second))
	last := time.Now()
	res, err := st.ReplaceOSM(ctx, a, features, func(done, total int) {
		if time.Since(last) > 15*time.Second {
			last = time.Now()
			log.Printf("%s: %d of %d", a.Name, done, total)
		}
	})
	if err != nil {
		return err
	}
	log.Printf("%s: done in %s. %d places in OpenStreetMap: %d confirm a listed place, %d are new, %d look like a listed place but not surely (not shown), %d removed",
		a.Name, time.Since(start).Round(time.Second), res.Total, res.Matched, res.Own, res.Held, res.Removed)
	return bikeLanes(ctx, st, a.Name, lanes)
}

func bikeLanes(ctx context.Context, st *store.Store, area string, lanes []osm.Lane) error {
	if err := st.ReplaceBikeLanes(ctx, area, lanes); err != nil {
		return err
	}
	log.Printf("%s: %d bike lanes and paths", area, len(lanes))
	return nil
}

// download fetches an extract into dir. path is "" when it has not changed since modified.
func download(ctx context.Context, from, dir, modified string) (path, lastModified string, err error) {
	u, err := url.Parse(from)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return "", "", errors.New("the address must start with https://")
	}
	ctx, cancel := context.WithTimeout(ctx, maxDownload)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, from, nil)
	if err != nil {
		return "", "", err
	}
	req.Header.Set("User-Agent", "OpenPlaces/0.x")
	if modified != "" {
		req.Header.Set("If-Modified-Since", modified)
	}
	r, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", "", err
	}
	defer r.Body.Close()
	if r.StatusCode == http.StatusNotModified {
		return "", modified, nil
	}
	if r.StatusCode != http.StatusOK {
		return "", "", errors.New(r.Status)
	}
	if r.ContentLength > maxExtract {
		return "", "", errors.New("the extract is too large; use a smaller one")
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return "", "", err
	}
	f, err := os.CreateTemp(dir, unfinished)
	if err != nil {
		return "", "", err
	}
	log.Printf("downloading %s (%d MB)", filepath.Base(u.Path), r.ContentLength>>20)
	n, err := io.Copy(f, io.LimitReader(r.Body, maxExtract+1))
	if err == nil && (n > maxExtract || r.ContentLength >= 0 && n != r.ContentLength) {
		err = errors.New("the download has the wrong size")
	}
	if err = errors.Join(err, f.Close()); err != nil {
		os.Remove(f.Name())
		return "", "", err
	}
	return f.Name(), r.Header.Get("Last-Modified"), nil
}
