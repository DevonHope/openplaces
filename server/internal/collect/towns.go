package collect

import (
	"bufio"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"strconv"
	"strings"

	"openplaces/internal/store"
)

// Town is a populated place from GeoNames.
type Town struct {
	Name     string
	Province string // GeoNames' code of the province or state
	Lat, Lon float64
	People   int // 0 when not known, as for most hamlets
}

// ReadTowns reads the populated places from a country file of GeoNames (tab-separated).
func ReadTowns(r io.Reader) ([]Town, error) {
	var out []Town
	sc := bufio.NewScanner(r)
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		f := strings.Split(sc.Text(), "\t")
		if len(f) < 15 || f[6] != "P" || slices.Contains([]string{"PPLH", "PPLQ", "PPLW", "PPLCH"}, f[7]) { // no longer there
			continue
		}
		lat, err1 := strconv.ParseFloat(f[4], 64)
		lon, err2 := strconv.ParseFloat(f[5], 64)
		if err := errors.Join(err1, err2); err != nil {
			return nil, err
		}
		people, _ := strconv.Atoi(f[14])
		out = append(out, Town{f[1], f[10], lat, lon, people})
	}
	return out, sc.Err()
}

// townRadius is how many km around its middle a town reaches: 1000 people to a km², and half
// as far again for what lies at its edge.
func townRadius(people int) float64 {
	return max(1, 1.5*math.Sqrt(float64(people)/1000/math.Pi))
}

// townTiles are the tiles of all towns, each once, those of the largest town first.
func townTiles(towns []Town) []store.Tile {
	towns = slices.Clone(towns)
	slices.SortStableFunc(towns, func(a, b Town) int { return cmp.Compare(b.People, a.People) })
	seen := map[store.Tile]bool{}
	var out []store.Tile
	for _, w := range towns {
		km := townRadius(w.People)
		dLat := km / 111.2
		dLon := dLat / math.Max(0.05, math.Cos(w.Lat*math.Pi/180))
		for _, t := range tilesIn(store.BBox{MinLon: w.Lon - dLon, MinLat: w.Lat - dLat, MaxLon: w.Lon + dLon, MaxLat: w.Lat + dLat}, minZoom) {
			// The box has corners, a town has none: only tiles that come within its radius.
			b := tileBBox(t)
			near := store.DistanceKm(w.Lat, w.Lon, min(max(w.Lat, b.MinLat), b.MaxLat), min(max(w.Lon, b.MinLon), b.MaxLon))
			if near <= km && !seen[t] {
				seen[t] = true
				out = append(out, t)
			}
		}
	}
	return out
}

// QueueTowns queues every town of one province as a background region, and returns how many
// tiles that is.
func QueueTowns(ctx context.Context, st *store.Store, user, name string, towns []Town) (int, error) {
	tiles := townTiles(towns)
	if len(tiles) == 0 {
		return 0, fmt.Errorf("%s has no towns", name)
	}
	box := tileBBox(tiles[0])
	for _, t := range tiles {
		b := tileBBox(t)
		box = store.BBox{MinLon: min(box.MinLon, b.MinLon), MinLat: min(box.MinLat, b.MinLat), MaxLon: max(box.MaxLon, b.MaxLon), MaxLat: max(box.MaxLat, b.MaxLat)}
	}
	_, err := queueTiles(ctx, st, store.Region{User: user, Name: name, BBox: [4]float64{box.MinLon, box.MinLat, box.MaxLon, box.MaxLat}, Background: true}, tiles)
	return len(tiles), err
}
