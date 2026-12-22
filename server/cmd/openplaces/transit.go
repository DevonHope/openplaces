package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"openplaces/internal/fetch"
	"openplaces/internal/gtfs"
	"openplaces/internal/store"
	"openplaces/internal/transit"
	"openplaces/internal/trips"
)

const transitUsage = `usage: openplaces transit list                       timetables for this server's area, and those it has
       openplaces transit add [-routes LIST] ID...    add from the catalogue
       openplaces transit add -name NAME -gtfs URL|FILE [-realtime URL,URL] [-routes LIST] ID
                                                     add one that is not in it; ID is a name of your own
       openplaces transit refresh [-force]           fetch what the publishers changed
       openplaces transit remove ID`

func transitCommand(args []string) error {
	if len(args) == 0 {
		return errors.New(transitUsage)
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	return withStore(func(st *store.Store) error {
		k := &transit.Keeper{Store: st, Dir: filepath.Join(dataDir(), "transit"), Fetch: fetch.New(), Log: log.Printf}
		feeds, err := st.TransitFeeds(ctx)
		if err != nil {
			return err
		}
		switch args[0] {
		case "list":
			return transitList(ctx, k, feeds)
		case "add":
			return errors.Join(transitAdd(ctx, k, feeds, args[1:]), prepareTrips(ctx, k))
		case "refresh":
			fs := flag.NewFlagSet("transit refresh", flag.ExitOnError)
			force := fs.Bool("force", false, "even if it was done today, or nothing changed")
			fs.Parse(args[1:])
			if len(feeds) == 0 {
				return errors.New("no timetables yet; see openplaces transit list")
			}
			return errors.Join(k.Update(ctx, feeds, *force), prepareTrips(ctx, k))
		case "remove":
			if len(args) != 2 || !slices.ContainsFunc(feeds, func(f store.TransitFeed) bool { return f.ID == args[1] }) {
				return errors.New("which one? See openplaces transit list")
			}
			return errors.Join(k.Remove(ctx, args[1]), prepareTrips(ctx, k))
		}
		return errors.New(transitUsage)
	})
}

// prepareTrips tells the trip planner's build what there is now, if this server has a trip planner.
func prepareTrips(ctx context.Context, k *transit.Keeper) error {
	dir := filepath.Join(dataDir(), "trips")
	if _, err := os.Stat(dir); err != nil || ctx.Err() != nil {
		return ctx.Err()
	}
	roads, err := trips.FetchRoads(ctx, k.Fetch, dir, os.Getenv("TRIPS_EXTRACT"), k.Log)
	if err != nil {
		return fmt.Errorf("trip planner: %w", err)
	}
	feeds, err := k.Store.TransitFeeds(ctx)
	if err != nil {
		return err
	}
	var all []trips.Timetable
	for _, f := range feeds {
		var s gtfs.Summary
		if err := json.Unmarshal(f.Summary, &s); err != nil {
			return err
		}
		all = append(all, trips.Timetable{ID: f.ID, Version: f.Version, Routes: f.Routes, Until: s.Last, Realtime: len(f.Realtime) > 0})
	}
	changed, err := trips.WriteInput(dir, roads, all, time.Now())
	if err == nil && changed {
		k.Log("trip planner: there is something new; run docker compose run --rm openplaces-trips-build")
	}
	return err
}

func transitList(ctx context.Context, k *transit.Keeper, feeds []store.TransitFeed) error {
	have := map[string]bool{}
	for _, f := range feeds {
		have[f.ID] = true
		var s gtfs.Summary
		if err := json.Unmarshal(f.Summary, &s); err != nil {
			return err
		}
		live := "no live data"
		if len(f.Realtime) > 0 {
			live = "live"
		}
		fmt.Printf("added  %-10s %s: %d routes, until %s, %s\n", f.ID, f.Name, s.Routes, s.Last, live)
	}
	area, ok, err := k.Store.Area(ctx)
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("this server has no places yet, so it can't tell which timetables fit")
	}
	all, err := transit.Catalogue(ctx, k.Fetch)
	if err != nil {
		return fmt.Errorf("the catalogue: %w", err)
	}
	fmt.Println("\nIn the Mobility Database and touching this server's area, the most local first:")
	for _, s := range transit.Suggest(all, area) {
		if have[s.ID] {
			continue
		}
		var notes []string
		if s.Status != "active" {
			notes = append(notes, "marked "+s.Status)
		}
		if s.Key {
			notes = append(notes, "needs a key, can't be added")
		}
		if len(s.Realtime) > 0 {
			notes = append(notes, "live data")
		} else if s.RealtimeKeys {
			notes = append(notes, "live data only with a key")
		}
		if s.Licence != "" {
			notes = append(notes, "terms: "+s.Licence)
		}
		fmt.Printf("%-10s %3.0f%% in the area  %s [%s]\n", s.ID, s.Share*100, s.Name, strings.Join(notes, "; "))
	}
	return nil
}

func transitAdd(ctx context.Context, k *transit.Keeper, feeds []store.TransitFeed, args []string) error {
	fs := flag.NewFlagSet("transit add", flag.ExitOnError)
	routes := fs.String("routes", "", "only these routes, separated by commas, or with a minus in front all but those: -routes=-99")
	name := fs.String("name", "", "what to call it, for one that is not in the catalogue")
	source := fs.String("gtfs", "", "its GTFS zip: an https address or a file")
	realtime := fs.String("realtime", "", "its GTFS-Realtime addresses, separated by commas")
	fs.Parse(args)
	ids := fs.Args()
	list := func(s string) []string {
		return strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' })
	}
	for _, id := range ids {
		if !transit.ValidID.MatchString(id) {
			return fmt.Errorf("%q is not a possible id: use small letters, digits, - and _", id)
		}
	}
	var add []store.TransitFeed
	if *source != "" {
		if len(ids) != 1 || *name == "" {
			return errors.New(transitUsage)
		}
		f := store.TransitFeed{ID: ids[0], Name: *name, Source: *source}
		for _, u := range append(list(*realtime), *source) {
			if _, ok := fetch.URL(u); !ok && (u != *source || strings.Contains(u, "://")) {
				return fmt.Errorf("%s is not an https address", u)
			}
		}
		f.Realtime = list(*realtime)
		add = append(add, f)
	} else {
		if len(ids) == 0 {
			return errors.New(transitUsage)
		}
		all, err := transit.Catalogue(ctx, k.Fetch)
		if err != nil {
			return fmt.Errorf("the catalogue: %w", err)
		}
		for _, id := range ids {
			i := slices.IndexFunc(all, func(l transit.Listed) bool { return l.ID == id })
			if i < 0 {
				return fmt.Errorf("the catalogue has no timetable %q", id)
			}
			l := all[i]
			if l.Key {
				return fmt.Errorf("%s needs a key", id)
			}
			add = append(add, store.TransitFeed{ID: id, Name: l.Name, Source: l.URL, Mirror: l.Mirror, Licence: l.Licence, Realtime: l.Realtime})
		}
	}
	for i := range add {
		add[i].Routes = list(*routes)
		for _, f := range feeds { // adding again changes it; the old timetable serves until the new one is in
			if f.ID == add[i].ID {
				add[i].Version, add[i].Summary, add[i].ImportedAt = f.Version, f.Summary, f.ImportedAt
			}
		}
	}
	return k.Update(ctx, add, true)
}
