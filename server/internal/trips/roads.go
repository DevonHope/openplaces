package trips

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"openplaces/internal/fetch"
)

const (
	roadsAge  = 30 * 24 * time.Hour // streets seldom change where people walk to a stop
	roadsMax  = 12 << 30
	roadsTime = 4 * time.Hour
)

type roadsFile struct {
	Source, ETag, Modified string
	CheckedAt              time.Time
}

// FetchRoads brings the OpenStreetMap extract for the walks to and between stops up to date, at most
// once a month. The planner needs one file; from is its address. It returns what names its content.
func FetchRoads(ctx context.Context, f *fetch.Fetcher, dir, from string, say func(string, ...any)) (string, error) {
	from = strings.TrimSpace(from)
	if from == "" {
		return "", errors.New("set TRIPS_EXTRACT in .env to the address of an OpenStreetMap extract")
	}
	if strings.ContainsAny(from, " \t") {
		return "", errors.New("the trip planner takes one extract: set TRIPS_EXTRACT in .env to a single address that covers the timetables")
	}
	path, note := filepath.Join(dir, "roads.osm.pbf"), filepath.Join(dir, "roads.json")
	var have roadsFile
	if b, err := os.ReadFile(note); err == nil {
		json.Unmarshal(b, &have)
	}
	_, err := os.Stat(path)
	if err != nil || have.Source != from {
		have = roadsFile{Source: from}
	}
	name := func() string { return fmt.Sprint(have.Source, " ", have.ETag, " ", have.Modified) }
	if time.Since(have.CheckedAt) < roadsAge {
		return name(), nil
	}
	ctx, cancel := context.WithTimeout(ctx, roadsTime)
	defer cancel()
	res, err := f.Request(ctx, from, map[string]string{"If-None-Match": have.ETag, "If-Modified-Since": have.Modified})
	if err != nil {
		if !have.CheckedAt.IsZero() { // the old one will do
			say("roads: %v; using those from before", err)
			return name(), nil
		}
		return "", fmt.Errorf("roads: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusNotModified {
		if res.ContentLength > roadsMax {
			return "", errors.New("roads: the extract is too large")
		}
		say("roads: downloading (%d MB)", max(res.ContentLength, 0)>>20)
		out, err := os.CreateTemp(dir, "roads-*.part")
		if err != nil {
			return "", err
		}
		defer os.Remove(out.Name())
		n, err := io.Copy(out, io.LimitReader(res.Body, roadsMax+1))
		if err == nil && (n > roadsMax || res.ContentLength >= 0 && n != res.ContentLength) {
			err = errors.New("the download has the wrong size")
		}
		if err = errors.Join(err, out.Chmod(0o644), out.Sync(), out.Close()); err != nil {
			return "", fmt.Errorf("roads: %w", err)
		}
		if err := os.Rename(out.Name(), path); err != nil {
			return "", err
		}
		have.ETag, have.Modified = res.Header.Get("ETag"), res.Header.Get("Last-Modified")
	}
	have.CheckedAt = time.Now()
	b, err := json.Marshal(have)
	if err != nil {
		return "", err
	}
	return name(), os.WriteFile(note, b, 0o644)
}
