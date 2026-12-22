package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"openplaces/internal/address"
	"openplaces/internal/fetch"
)

const addressUsage = `usage: openplaces addresses add -osm URL|FILE [-bbox W,S,E,N] ID
                                      streets, crossings and addresses of an OpenStreetMap extract
       openplaces addresses add -list URL|FILE -format nar|openaddresses|csv [options] ID
                                      an official address list; ID is a short name of your own
       openplaces addresses list      what this server has, and where
       openplaces addresses refresh [-force]
       openplaces addresses remove ID
Options and sources: docs/ADDRESSES.md`

func addressCommand(args []string) error {
	if len(args) == 0 {
		return errors.New(addressUsage)
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	k := &address.Keeper{Dir: filepath.Join(dataDir(), "addresses"), Fetch: fetch.New(), Log: log.Printf}
	if args[0] == "list" {
		return addressList(ctx, k)
	}
	unlock, err := k.Lock(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	switch args[0] {
	case "add":
		s, err := addressSource(args[1:])
		if err != nil {
			return err
		}
		return k.Add(ctx, s)
	case "refresh":
		f := flag.NewFlagSet("addresses refresh", flag.ExitOnError)
		force := f.Bool("force", false, "import again even what has not changed")
		f.Parse(args[1:])
		return k.Refresh(ctx, *force)
	case "remove":
		if len(args) != 2 {
			return errors.New("which one? See openplaces addresses list")
		}
		return k.Remove(ctx, args[1])
	}
	return errors.New(addressUsage)
}

func addressSource(args []string) (address.Source, error) {
	f := flag.NewFlagSet("addresses add", flag.ExitOnError)
	extract := f.String("osm", "", "an .osm.pbf extract")
	list := f.String("list", "", "an address list: .csv, .geojson, .gz or .zip")
	format := f.String("format", "csv", strings.Join(address.Formats, ", "))
	columns := f.String("columns", "", "csv: number=COLUMN,street=COLUMN+COLUMN,lat=COLUMN,lon=COLUMN and so on")
	where := f.String("where", "", "only rows with COLUMN=VALUE (several with commas)")
	city := f.String("city", "", "the municipality, when the list has only one")
	region := f.String("region", "", "the province or state, when the list has no column for it")
	bbox := f.String("bbox", "", "only this rectangle: west,south,east,north")
	name := f.String("name", "", "what to call the source")
	credit := f.String("credit", "", "the credit its licence asks for")
	licence := f.String("licence", "", "address of the licence")
	f.Parse(args)
	s := address.Source{ID: f.Arg(0), Name: *name, Credit: *credit, URL: *licence, From: *extract + *list, OSM: *extract != ""}
	if f.NArg() != 1 || (*extract == "") == (*list == "") {
		return s, errors.New(addressUsage)
	}
	if !address.ValidID.MatchString(s.ID) {
		return s, errors.New("the ID may have small letters, digits, - and _")
	}
	if strings.Contains(s.From, "://") {
		if u, ok := fetch.URL(s.From); !ok || u != s.From {
			return s, errors.New("the address must start with https://")
		}
	}
	s.Layout = address.Layout{City: *city, Region: *region}
	if *bbox != "" {
		var b [4]float64
		parts := strings.Split(*bbox, ",")
		for i := range b {
			var err error
			if len(parts) == 4 {
				b[i], err = strconv.ParseFloat(strings.TrimSpace(parts[i]), 64)
			}
			if len(parts) != 4 || err != nil {
				return s, errors.New("-bbox must be west,south,east,north")
			}
		}
		if b[0] >= b[2] || b[1] >= b[3] {
			return s, errors.New("-bbox must be west,south,east,north")
		}
		s.Layout.Box = &b
	}
	set := func(to *string, value string) {
		if *to == "" {
			*to = value
		}
	}
	if s.OSM {
		set(&s.Name, "OpenStreetMap")
		set(&s.Credit, "© OpenStreetMap contributors")
		set(&s.URL, "https://www.openstreetmap.org/copyright")
		return s, nil
	}
	if !slices.Contains(address.Formats, *format) {
		return s, fmt.Errorf("-format is one of %s", strings.Join(address.Formats, ", "))
	}
	s.Layout.Format = *format
	if *format == "csv" {
		var err error
		if s.Layout.Columns, err = address.ParseColumns(*columns); err != nil {
			return s, fmt.Errorf("-columns: %w", err)
		}
	}
	if *where != "" {
		s.Layout.Where = map[string]string{}
		for _, p := range strings.Split(*where, ",") {
			k, v, ok := strings.Cut(p, "=")
			if !ok {
				return s, errors.New("-where is written COLUMN=VALUE")
			}
			s.Layout.Where[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	if *format == "nar" {
		set(&s.Name, "National Address Register")
		set(&s.Credit, "Adapted from Statistics Canada, National Address Register. This does not constitute an endorsement by Statistics Canada of this product.")
		set(&s.URL, "https://www.statcan.gc.ca/en/reference/licence")
	}
	if s.Name == "" || s.Credit == "" {
		return s, errors.New("-name and -credit are needed: the list's licence says what credit it wants")
	}
	return s, nil
}

func addressList(ctx context.Context, k *address.Keeper) error {
	sources, err := k.Sources()
	if err != nil {
		return err
	}
	if len(sources) == 0 {
		return errors.New("no addresses yet; see docs/ADDRESSES.md")
	}
	cover, from, err := k.Covered(ctx)
	if errors.Is(err, fs.ErrNotExist) {
		return errors.New("the address file is missing; run addresses refresh -force")
	}
	if err != nil {
		return err
	}
	for _, s := range sources {
		fmt.Printf("%-12s %s, imported %s\n", s.ID, s.Name, s.ImportedAt.Format("2006-01-02"))
	}
	total := 0
	fmt.Println("\nAddresses taken from each, best source first:")
	for _, c := range from {
		fmt.Printf("%9d  %s\n", c.Houses, c.Name)
		total += c.Houses
	}
	fmt.Printf("%9d  in all, in %d municipalities:\n\n", total, len(cover))
	const most = 60
	for i, c := range cover {
		if i == most {
			fmt.Printf("           and %d smaller ones\n", len(cover)-most)
			break
		}
		city := c.City
		if city == "" {
			city = "(no town given)"
		}
		fmt.Printf("%9d  %s %s\n", c.Houses, city, c.Region)
	}
	return nil
}
