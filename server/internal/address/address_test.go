package address

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"openplaces/internal/fetch"
)

var ctx = context.Background()

// springfield is a made-up town: a trusted list, a wider one with postcodes and blocks,
// and roads as OpenStreetMap has them.
func springfield(t *testing.T) *index {
	t.Helper()
	dir := t.TempDir()
	list := func(name string, rs []Record) string {
		p := filepath.Join(dir, name)
		w, err := newRecordWriter(p)
		if err != nil {
			t.Fatal(err)
		}
		for i := range rs {
			w.put(&rs[i])
		}
		if err := w.close(); err != nil {
			t.Fatal(err)
		}
		return p
	}
	var local, wide, roads []Record
	add := func(to *[]Record, n int, suffix, street, locality, city, code string, lat, lon float64, block bool) {
		*to = append(*to, Record{Number: Number{uint32(n), suffix}, Street: street, Locality: locality, City: city, Region: "EX", Postcode: code, Lat: lat, Lon: lon, Block: block})
	}
	for n := 2; n <= 100; n += 2 {
		if n == 50 {
			continue
		}
		add(&local, n, "", "Harbour St", "Oldtown", "Springfield", "", 51.5, -0.12+float64(n)*1e-4, false)
		add(&wide, n, "", "HARBOUR ST", "OLDTOWN", "Springfield", "AB12CD", 51.5003, -0.12+float64(n)*1e-4, n%4 == 0)
	}
	add(&local, 12, "A", "Harbour St", "Oldtown", "Springfield", "", 51.5001, -0.1188, false)
	add(&wide, 88, "", "Harbour St", "Farport", "Farport", "XY98ZZ", 53, -2, false)
	add(&wide, 88, "", "Harbour Hill Rd", "Oldtown", "Springfield", "AB12CE", 51.51, -0.12, false)
	add(&wide, 7, "", "Queen St W", "Oldtown", "Springfield", "AB12CF", 51.505, -0.125, false)
	add(&wide, 7, "", "Queen St E", "Oldtown", "Springfield", "AB12CG", 51.505, -0.115, false)
	add(&wide, 3000, "", "7 HWY", "Farport", "Farport", "XY98ZY", 53.01, -2, false)
	add(&wide, 5, "", "Beach Ave", "Oldtown", "Springfield", "AB12CH", 51.52, -0.13, true)
	add(&roads, 14, "", "Harbour Street", "Springfield", "Springfield", "", 51.4999, -0.1186, false) // both know it
	add(&roads, 101, "", "Harbour Street", "Springfield", "Springfield", "", 51.5, -0.1099, false)   // only here
	cross := func(a, b string, lat, lon float64) {
		roads = append(roads, Record{kind: isCrossing, Street: a, Street2: b, Lat: lat, Lon: lon})
	}
	cross("Harbour Street", "Mill Lane", 51.5, -0.115)
	cross("Queen Street West", "Mill Lane", 51.505, -0.12)
	cross("Queen Street East", "Mill Lane", 51.505, -0.12)
	roads = append(roads, Record{kind: isStreet, Street: "Mill Lane", Lat: 51.502, Lon: -0.12}, Record{kind: isPlace, Street: "The Docks", Locality: "neighbourhood", Lat: 51.5, Lon: -0.119})
	for i := range roads {
		roads[i].Region = ""
	}
	path := filepath.Join(dir, fileName)
	built, err := Build(ctx, path, dir, []BuildSource{{File: list("a", local), Name: "Springfield"}, {File: list("b", wide), Name: "Register"}, {File: list("c", roads), Name: "Roads", Loose: true}})
	if err != nil {
		t.Fatal(err)
	}
	if built.Houses != 50+6+1 || built.Crossings != 3 {
		t.Errorf("built %+v", built)
	}
	left, _ := filepath.Glob(filepath.Join(dir, "build-*"))
	if len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
	ix, err := open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ix.close)
	return ix
}

func TestSearch(t *testing.T) {
	ix := springfield(t)
	near := [2]float64{51.501, -0.118}
	for _, c := range []struct{ text, match, label string }{
		{"88 Harbour St", Exact, "88 Harbour St, Oldtown, EX AB1 2CD"},
		{"88 harbour street, oldtown", Exact, "88 Harbour St, Oldtown"},
		{"88 Harbour St Springfield", Exact, "88 Harbour St, Oldtown"},
		{"88 Harbour St, Farport", Exact, "88 Harbour St, Farport"},
		{"88 Harbour St XY9 8ZZ", Exact, "88 Harbour St, Farport"},
		{"88 harb", Exact, "88 Harbour St, Oldtown"},
		{"88 habrour st", Exact, "88 Harbour St, Oldtown"},
		{"88 harbor", Exact, "88 Harbour St, Oldtown"},
		{"harbour st 88", Exact, "88 Harbour St, Oldtown"},
		{"1204-88 Harbour St", Exact, "1204-88 Harbour St, Oldtown"},
		{"88 Harbour St unit 1204", Exact, "1204-88 Harbour St, Oldtown"},
		{"Apt 5B, 88 Harbour St", Exact, "5B-88 Harbour St, Oldtown"},
		{"88 Harbour St 1204", Exact, "1204-88 Harbour St, Oldtown"},
		{"12a harbour st", Exact, "12A Harbour St, Oldtown"},
		{"14B Harbour St", Near, "14B Harbour St, Oldtown"},
		{"50 Harbour St", Near, "50 Harbour St, Oldtown"},
		{"110 Harbour St", Near, "110 Harbour St, Oldtown"},
		{"9000 Harbour St", Street, "Harbour St, Oldtown"},
		{"harbour st", Street, "Harbour St, Oldtown"},
		{"7 queen st", Exact, "7 Queen St"},
		{"7 queen st east", Exact, "7 Queen St E, Oldtown"},
		{"7 queen w", Exact, "7 Queen St W, Oldtown"},
		{"3000 highway 7", Exact, "3000 Hwy 7, Farport"},
		{"harbour and mill", CrossingOf, "Harbour St & Mill Lane, Oldtown"},
		{"corner of mill lane & harbour st", CrossingOf, "Mill Lane & Harbour St, Oldtown"},
		{"queen/mill", CrossingOf, "Queen St & Mill Lane, Oldtown"},
		{"AB1 2CD", PostcodeArea, "AB1 2CD, Oldtown, EX"},
		{"Farport", Area, "Farport, EX"},
		{"the docks", Area, "The Docks, Springfield, EX"},
	} {
		a, err := ix.Search(ctx, Query{c.text, &near, 5})
		if err != nil {
			t.Fatal(err)
		}
		if len(a.Results) == 0 || a.Results[0].Match != c.match || !strings.HasPrefix(a.Results[0].Label, c.label) {
			t.Errorf("%q: %+v", c.text, a.Results)
		}
	}
	for _, text := range []string{"", " ", ",", "88", "pizza", "-", "&", "a & b", "1/2", "\x00", strings.Repeat("a ", 100), "88 88 88 88 88 88 88 88 88 88 88 88 88 88 88 88", "#", "unit 5", "%_", "'; DROP TABLE streets"} {
		if a, err := ix.Search(ctx, Query{text, nil, 5}); err != nil || a.Results == nil || a.Likely {
			t.Errorf("%q: %+v %v", text, a, err)
		}
	}
}

func TestSaysStreet(t *testing.T) {
	for _, c := range []struct {
		text, street string
		want         bool
	}{
		{"mill lane", "Mill Lane", true},
		{"queen street west", "Queen St W", true},
		{"mill park", "Mill Park Lane", false},
		{"mill", "Mill Lane", false},
		{"cafe, mill lane", "Mill Lane", false},
	} {
		if got := saysStreet(c.text, c.street); got != c.want {
			t.Errorf("%q for %q: %v", c.text, c.street, got)
		}
	}
}

func TestHonestAboutMissingNumbers(t *testing.T) {
	ix := springfield(t)
	get := func(text string) Result {
		a, err := ix.Search(ctx, Query{text, nil, 1})
		if err != nil || len(a.Results) != 1 {
			t.Fatalf("%q: %+v %v", text, a, err)
		}
		return a.Results[0]
	}
	if r := get("50 Harbour St Oldtown"); r.Accuracy != "between" || fmt.Sprint(r.Closest) != "[48 52]" || r.Lon < -0.1151 || r.Lon > -0.1149 {
		t.Errorf("%+v", r)
	}
	if r := get("110 Harbour St Oldtown"); fmt.Sprint(r.Closest) != "[100]" || r.Accuracy != "building" {
		t.Errorf("%+v", r)
	}
	if r := get("5 Beach Ave"); r.Accuracy != "block" {
		t.Errorf("%+v", r)
	}
	// The better source's position, the other one's postcode.
	if r := get("88 Harbour St Oldtown"); r.Lat != 51.5 || r.Source != "Springfield" || r.Postcode != "AB1 2CD" || r.City != "Springfield" || r.Distance != nil {
		t.Errorf("%+v", r)
	}
	if r := get("101 Harbour St"); r.Locality != "Oldtown" || r.Source != "Roads" {
		t.Errorf("an address of the loose source has the official town: %+v", r)
	}
}

func TestReverse(t *testing.T) {
	ix := springfield(t)
	r, err := ix.Reverse(ctx, 51.50005, -0.1112)
	if err != nil || r == nil || r.Label != "88 Harbour St, Oldtown, EX AB1 2CD" || r.Match != Exact || *r.Distance > 10 {
		t.Errorf("%+v %v", r, err)
	}
	if r, _ := ix.Reverse(ctx, 51.512, -0.12); r == nil || r.Match != Near || r.Street != "Harbour Hill Rd" {
		t.Errorf("%+v", r)
	}
	if r, err := ix.Reverse(ctx, 10, 10); r != nil || err != nil {
		t.Errorf("in the middle of nowhere: %+v %v", r, err)
	}
}

func TestKeeper(t *testing.T) {
	list := "LON,LAT,NUMBER,STREET,CITY,REGION,POSTCODE\n"
	for i := 1; i <= 20; i++ {
		list += fmt.Sprintf("-0.1%02d,51.5,%d,MILL RD,OLDTOWN,EX,AB12CD\n", i, i)
	}
	asked, sent := 0, 0
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked++
		w.Header().Set("ETag", fmt.Sprintf("%q", fmt.Sprint(len(list))))
		if r.Header.Get("If-None-Match") == w.Header().Get("ETag") {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		sent++
		w.Write([]byte(list))
	}))
	defer srv.Close()
	f := fetch.NewFor(func(netip.Addr) bool { return true })
	f.Client = srv.Client()
	k := &Keeper{Dir: filepath.Join(t.TempDir(), "addresses"), Fetch: f, Log: t.Logf}
	unlock, err := k.Lock(ctx)
	if err != nil {
		t.Fatal(err)
	}
	short, cancel := context.WithTimeout(ctx, 20*time.Millisecond)
	defer cancel()
	if _, err := k.Lock(short); err == nil {
		t.Error("two commands at once")
	}
	defer unlock()
	s := New(k.Dir)
	if _, err := s.Search(ctx, Query{"5 Mill Rd", nil, 5}); err != ErrNone {
		t.Errorf("without addresses: %v", err)
	}
	if err := k.Add(ctx, Source{ID: "a", Name: "A", Credit: "c", From: srv.URL, Layout: Layout{Format: "openaddresses"}}); err != nil {
		t.Fatal(err)
	}
	find := func(text string) string {
		a, err := s.Search(ctx, Query{text, nil, 5})
		if err != nil || len(a.Results) == 0 {
			return fmt.Sprint(err)
		}
		return a.Results[0].Match + " " + a.Results[0].Label
	}
	if got := find("5 Mill Rd"); got != "exact 5 Mill Rd, Oldtown, EX AB1 2CD" {
		t.Error(got)
	}
	if err := k.Refresh(ctx, false); err != nil || asked != 2 || sent != 1 {
		t.Errorf("not changed, but %v, asked %d, sent %d", err, asked, sent)
	}
	// A running server moves to the new file.
	list += "-0.2,51.5,77,NEW RD,OLDTOWN,EX,AB12CD\n"
	done := make(chan bool)
	for range 4 { // while people search
		go func() {
			for range 50 {
				if got := find("5 Mill Rd"); !strings.HasPrefix(got, "exact") {
					t.Errorf("during a refresh: %s", got)
				}
			}
			done <- true
		}()
	}
	if err := k.Refresh(ctx, false); err != nil {
		t.Fatal(err)
	}
	for range 4 {
		<-done
	}
	for i := 0; find("77 New Rd") != "exact 77 New Rd, Oldtown, EX AB1 2CD"; i++ {
		if i > 200 {
			t.Fatal(find("77 New Rd"))
		}
		time.Sleep(10 * time.Millisecond)
	}
	// Half a list is no reason to forget the other half.
	list = list[:200]
	if err := k.Refresh(ctx, false); err == nil || !strings.Contains(err.Error(), "incomplete") {
		t.Errorf("%v", err)
	}
	if got := find("18 Mill Rd"); !strings.HasPrefix(got, "exact") {
		t.Error(got)
	}
	cover, from, err := k.Covered(ctx)
	if err != nil || len(cover) != 1 || cover[0].Houses != 21 || len(from) != 1 {
		t.Errorf("%+v %+v %v", cover, from, err)
	}
	if err := k.Remove(ctx, "a"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Search(ctx, Query{"5 Mill Rd", nil, 5}); err != ErrNone {
		t.Errorf("after removing: %v", err)
	}
	files, _ := os.ReadDir(k.Dir)
	for _, f := range files {
		if n := f.Name(); n != "lock" && n != "sources.json" {
			t.Errorf("left behind: %s", n)
		}
	}
}

func TestFullDiskKeepsTheSources(t *testing.T) {
	if _, err := os.Stat("/dev/full"); err != nil {
		t.Skip(err)
	}
	k := &Keeper{Dir: t.TempDir(), Log: t.Logf}
	if err := k.save([]Source{{ID: "a"}}); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/dev/full", k.file()+".part"); err != nil {
		t.Fatal(err)
	}
	if err := k.save([]Source{{ID: "b"}}); err == nil {
		t.Error("the failure went unnoticed")
	}
	if l, err := k.Sources(); err != nil || len(l) != 1 || l[0].ID != "a" {
		t.Errorf("%+v %v", l, err)
	}
}
