package transit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"openplaces/internal/fetch"
	"openplaces/internal/gtfs"
	"openplaces/internal/lock"
	"openplaces/internal/store"
)

// In the data folder, transit/<feed>/ holds gtfs.zip, the timetable as published (trip
// planners such as MOTIS read it as it is), and feed-<version>.db, made from it.
// Agencies publish the next period's timetable some days early. It waits there as
// next-<its first day>.zip, and the one that runs stays in use until that day.
// transit/map-<version>.db is the drawn network of all feeds.

// ValidID keeps feed ids usable as folder names and in addresses.
var ValidID = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

const (
	minAge      = 20 * time.Hour // between two looks at a publisher's file: at most daily
	downloadMax = 30 * time.Minute
)

// Keeper imports and refreshes feeds. It works next to a running server.
type Keeper struct {
	Store *store.Store
	Dir   string // the data folder's transit
	Fetch *fetch.Fetcher
	Log   func(format string, args ...any)
}

// Open opens the timetable in use.
func (k *Keeper) Open(f store.TransitFeed) (*gtfs.Feed, error) {
	return gtfs.Open(feedFile(k.Dir, f.ID, f.Version))
}

func (k *Keeper) folder(id string) string { return filepath.Join(k.Dir, id) }

func feedFile(dir, id string, version int64) string {
	return filepath.Join(dir, id, fmt.Sprintf("feed-%d.db", version))
}

func mapFile(dir string, version int64) string {
	return filepath.Join(dir, fmt.Sprintf("map-%d.db", version))
}

// Lock keeps two commands that change timetables from working at the same time. It waits for the
// other one, which may be the server's own nightly refresh. Read the feeds after it.
func (k *Keeper) Lock(ctx context.Context) (func(), error) {
	unlock, err := lock.Folder(ctx, k.Dir, func() { k.Log("waiting for another transit command to finish") })
	if err == nil {
		lock.Clean(k.Dir, "*/new-*.zip", "*/feed-*.db.part*", "map-*.db.part*")
	}
	return unlock, err
}

// Update brings feeds up to date and redraws the map if any changed. With force it asks
// again even when it did today, and imports again what has not changed.
func (k *Keeper) Update(ctx context.Context, feeds []store.TransitFeed, force bool) error {
	changed := false
	var failed []error
	for _, f := range feeds {
		did, err := k.update(ctx, f, force)
		changed = changed || did
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			// One publisher's trouble doesn't keep the others from being refreshed.
			k.Log("%s: %v; what was there stays", f.ID, err)
			failed = append(failed, fmt.Errorf("%s: %w", f.ID, err))
		}
	}
	if changed {
		failed = append(failed, k.Draw(ctx))
	}
	return errors.Join(failed...)
}

func (k *Keeper) update(ctx context.Context, f store.TransitFeed, force bool) (bool, error) {
	today := time.Now().Format(time.DateOnly)
	waiting, starts := k.waiting(f.ID)
	due := waiting != "" && starts <= today
	if !force && !due && f.Version > 0 && time.Since(f.CheckedAt) < minAge {
		k.Log("%s: already checked today", f.ID)
		return false, nil
	}
	if err := os.MkdirAll(k.folder(f.ID), 0o755); err != nil {
		return false, err
	}
	fresh, err := k.obtain(ctx, &f, force)
	if err != nil && !due {
		return false, err
	}
	if err != nil { // what waits here doesn't need the publisher
		k.Log("%s: %v", f.ID, err)
	}
	f.CheckedAt = time.Now()
	if fresh == "" && due {
		fresh = waiting
	}
	if fresh == "" {
		k.Log("%s: the timetable has not changed", f.ID)
		return false, k.Store.PutTransitFeed(ctx, f)
	}
	if fresh != waiting { // that one is only gone once it is in use
		defer os.Remove(fresh)
	}
	start := time.Now()
	version := start.UnixNano()
	part := feedFile(k.Dir, f.ID, version) + ".part"
	defer os.Remove(part)
	sum, err := gtfs.Import(ctx, fresh, part, f.Routes)
	if err != nil {
		return false, err
	}
	if sum.First > today && f.Version > 0 {
		var now gtfs.Summary
		if err := json.Unmarshal(f.Summary, &now); err != nil {
			return false, err
		}
		if now.First <= today && now.Last >= today {
			k.Log("%s: the next timetable starts on %s; the one until %s stays in use", f.ID, sum.First, now.Last)
			next := filepath.Join(k.folder(f.ID), "next-"+sum.First+".zip")
			if waiting != "" && waiting != next {
				os.Remove(waiting)
			}
			if err := os.Rename(fresh, next); err != nil {
				return false, err
			}
			return false, k.Store.PutTransitFeed(ctx, f)
		}
	}
	if sum.Last < today {
		k.Log("%s: this timetable ended on %s; the publisher has not replaced it yet", f.ID, sum.Last)
	}
	if err := errors.Join(os.Rename(part, feedFile(k.Dir, f.ID, version)), os.Rename(fresh, filepath.Join(k.folder(f.ID), "gtfs.zip"))); err != nil {
		return false, err
	}
	f.Version, f.ImportedAt = version, time.Now()
	if f.Summary, err = json.Marshal(sum); err != nil {
		return false, err
	}
	if err := k.Store.PutTransitFeed(ctx, f); err != nil {
		return false, err
	}
	k.tidy(k.folder(f.ID), "feed-", version)
	if waiting != "" { // in use now, or replaced
		os.Remove(waiting)
	}
	k.Log("%s: %s. %d routes, %d stops, %d trips, %d stop times, from %s to %s, in %s", f.ID, strings.Join(sum.Agencies, ", "), sum.Routes, sum.Stops, sum.Trips, sum.StopTimes,
		sum.First, sum.Last, time.Since(start).Round(100*time.Millisecond))
	if sum.Skipped > 0 {
		k.Log("%s: left out %d trips without days or stops", f.ID, sum.Skipped)
	}
	return true, nil
}

// waiting finds the timetable that is here but hasn't started, and its first day.
func (k *Keeper) waiting(id string) (file, starts string) {
	all, _ := filepath.Glob(filepath.Join(k.folder(id), "next-*.zip"))
	if len(all) == 0 {
		return "", ""
	}
	return all[0], strings.TrimSuffix(strings.TrimPrefix(filepath.Base(all[0]), "next-"), ".zip")
}

// tidy deletes the files of other versions. A server that has the previous one open can
// still read it until it closes it.
func (k *Keeper) tidy(dir, prefix string, keep int64) {
	all, _ := filepath.Glob(filepath.Join(dir, prefix+"*.db*"))
	for _, f := range all {
		if filepath.Base(f) != prefix+strconv.FormatInt(keep, 10)+".db" {
			os.Remove(f)
		}
	}
}

// obtain gets the zip into a temporary file next to the old one. "" means it has not changed.
func (k *Keeper) obtain(ctx context.Context, f *store.TransitFeed, force bool) (string, error) {
	out, err := os.CreateTemp(k.folder(f.ID), "new-*.zip")
	if err != nil {
		return "", err
	}
	keep := false
	defer func() {
		out.Close()
		if !keep {
			os.Remove(out.Name())
		}
	}()
	if err := out.Chmod(0o644); err != nil { // a trip planner's container has to read it
		return "", err
	}
	copyIn := func(r io.Reader) error {
		n, err := io.Copy(out, io.LimitReader(r, gtfs.MaxZip+1))
		if err == nil && n > gtfs.MaxZip {
			err = fmt.Errorf("larger than %d MB", gtfs.MaxZip>>20)
		}
		return errors.Join(err, out.Sync())
	}
	if !strings.Contains(f.Source, "://") {
		in, err := os.Open(f.Source)
		if err != nil {
			return "", err
		}
		defer in.Close()
		info, err := in.Stat()
		if err != nil {
			return "", err
		}
		modified := info.ModTime().UTC().Format(http.TimeFormat)
		if !force && f.Version > 0 && f.Modified == modified {
			return "", nil
		}
		f.Modified = modified
		keep = true
		return out.Name(), copyIn(in)
	}
	ctx, cancel := context.WithTimeout(ctx, downloadMax)
	defer cancel()
	head := map[string]string{}
	if !force && f.Version > 0 {
		head = map[string]string{"If-None-Match": f.ETag, "If-Modified-Since": f.Modified}
	}
	res, err := k.Fetch.Request(ctx, f.Source, head)
	var gone *fetch.StatusError
	if errors.As(err, &gone) && (gone.Status == http.StatusNotFound || gone.Status == http.StatusGone) && f.Mirror != "" {
		k.Log("%s: the publisher's file is gone; using the Mobility Database's copy", f.ID)
		res, err = k.Fetch.Request(ctx, f.Mirror, head)
	}
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusNotModified {
		return "", nil
	}
	etag, modified := res.Header.Get("ETag"), res.Header.Get("Last-Modified")
	if !force && f.Version > 0 && (etag != "" && etag == f.ETag || etag == "" && modified != "" && modified == f.Modified) {
		return "", nil // it doesn't do conditional requests
	}
	if res.ContentLength > gtfs.MaxZip {
		return "", errors.New("the file is too large")
	}
	k.Log("%s: downloading (%d MB)", f.ID, max(res.ContentLength, 0)>>20)
	if err := copyIn(res.Body); err != nil {
		return "", err
	}
	f.ETag, f.Modified = etag, modified
	keep = true
	return out.Name(), nil
}

// Draw makes the map of all feeds anew.
func (k *Keeper) Draw(ctx context.Context) error {
	start := time.Now()
	feeds, err := k.Store.TransitFeeds(ctx)
	if err != nil {
		return err
	}
	open := map[string]*gtfs.Feed{}
	defer func() {
		for _, f := range open {
			f.Close()
		}
	}()
	for _, f := range feeds {
		if f.Version == 0 {
			continue
		}
		if open[f.ID], err = gtfs.Open(feedFile(k.Dir, f.ID, f.Version)); err != nil {
			delete(open, f.ID)
			return err
		}
	}
	version := start.UnixNano()
	part := mapFile(k.Dir, version) + ".part"
	defer os.Remove(part)
	if err := gtfs.DrawMap(ctx, part, open); err != nil {
		return err
	}
	if err := os.Rename(part, mapFile(k.Dir, version)); err != nil {
		return err
	}
	if err := k.Store.SetTransitMap(ctx, version); err != nil {
		return err
	}
	k.tidy(k.Dir, "map-", version)
	k.Log("drew the map in %s", time.Since(start).Round(100*time.Millisecond))
	return nil
}

// Remove forgets a feed and deletes its files.
func (k *Keeper) Remove(ctx context.Context, id string) error {
	if err := k.Store.DeleteTransitFeed(ctx, id); err != nil {
		return err
	}
	if err := os.RemoveAll(k.folder(id)); err != nil {
		return err
	}
	return k.Draw(ctx)
}
