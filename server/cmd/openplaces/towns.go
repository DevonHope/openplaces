package main

import (
	"archive/zip"
	"bytes"
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"os/signal"
	"regexp"
	"slices"
	"strings"
	"syscall"

	"openplaces/internal/collect"
	"openplaces/internal/fetch"
	"openplaces/internal/store"
)

const geoNames = "https://download.geonames.org/export/dump/"

// addTowns queues every city, town and village of a country, one region for each province or
// state, worked through one after another when nothing more urgent waits.
func addTowns(args []string) error {
	fs := flag.NewFlagSet("add-towns", flag.ExitOnError)
	user := fs.String("user", "", "owner's sign-in name")
	country := fs.String("country", "", "two-letter code, such as CA")
	only := fs.String("only", "", "these provinces or states, in this order, separated by commas (default: all, the most people first)")
	dry := fs.Bool("dry-run", false, "only say what would be queued")
	fs.Parse(args)
	if *user == "" || !regexp.MustCompile(`^[A-Z]{2}$`).MatchString(*country) {
		return errors.New("-user and -country (two capital letters) are required")
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	names, err := provinces(ctx, *country)
	if err != nil {
		return fmt.Errorf("names of the provinces: %w", err)
	}
	towns, err := towns(ctx, *country)
	if err != nil {
		return fmt.Errorf("list of towns: %w", err)
	}
	by, people := map[string][]collect.Town{}, map[string]int{}
	for _, t := range towns {
		if names[t.Province] != "" {
			by[t.Province] = append(by[t.Province], t)
			people[t.Province] += t.People
		}
	}
	var order []string
	if *only == "" {
		for code := range by {
			order = append(order, code)
		}
		slices.SortFunc(order, func(a, b string) int { return cmp.Or(cmp.Compare(people[b], people[a]), cmp.Compare(a, b)) })
	} else {
	next:
		for _, want := range strings.Split(*only, ",") {
			for code, name := range names {
				if strings.EqualFold(name, strings.TrimSpace(want)) {
					order = append(order, code)
					continue next
				}
			}
			return fmt.Errorf("no province or state called %q", want)
		}
	}
	return withStore(func(st *store.Store) error {
		for _, code := range order {
			if *dry {
				log.Printf("%s: %d towns", names[code], len(by[code]))
				continue
			}
			n, err := collect.QueueTowns(ctx, st, *user, names[code]+": cities and towns", by[code])
			if err != nil {
				return err
			}
			log.Printf("%s: %d towns in %d tiles", names[code], len(by[code]), n)
		}
		if !*dry {
			log.Print("restart the server to begin. Town data from GeoNames (geonames.org), CC BY 4.0")
		}
		return nil
	})
}

func geoNamesFile(ctx context.Context, name string) ([]byte, error) {
	res, err := fetch.New().Request(ctx, geoNames+name, nil)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	return fetch.ReadAll(res.Body, 200<<20)
}

// provinces returns the names of a country's provinces or states by GeoNames' code.
func provinces(ctx context.Context, country string) (map[string]string, error) {
	b, err := geoNamesFile(ctx, "admin1CodesASCII.txt")
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, l := range strings.Split(string(b), "\n") {
		f := strings.Split(l, "\t")
		if code, ok := strings.CutPrefix(f[0], country+"."); ok && len(f) > 1 {
			out[code] = strings.TrimSpace(f[1])
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("none for %s", country)
	}
	return out, nil
}

func towns(ctx context.Context, country string) ([]collect.Town, error) {
	b, err := geoNamesFile(ctx, country+".zip")
	if err != nil {
		return nil, err
	}
	z, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		return nil, err
	}
	f, err := z.Open(country + ".txt")
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return collect.ReadTowns(f)
}
