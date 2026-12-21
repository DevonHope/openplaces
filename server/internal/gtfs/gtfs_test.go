package gtfs

import (
	"archive/zip"
	"context"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"openplaces/internal/mvt"
)

var ctx = context.Background()

// springfield is a made-up city with a tram, a bus, a ferry by frequency and a night line.
func springfield() map[string]string {
	return map[string]string{
		"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\nA,Springfield Transit,https://example.org,Europe/London\n",
		"routes.txt": "\ufeffroute_id,agency_id,route_short_name,route_long_name,route_type,route_color,route_text_color\n" +
			"T1,A,1,Harbour,0,FF0000,FFFFFF\nB7,A,7,Hill,3,FFFFFF,000000\nF,A,,River Ferry,4,,\nN,A,N1,Night,3,0000FF,FFFFFF\nX,A,99,Staff,3,,\n",
		"calendar.txt":       "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\nWK,1,1,1,1,1,0,0," + d(-10) + "," + d(60) + "\nALL,1,1,1,1,1,1,1," + d(-10) + "," + d(60) + "\n",
		"calendar_dates.txt": "service_id,date,exception_type\nALL," + d(3) + ",2\n",
		"stops.txt": "stop_id,stop_code,stop_name,stop_lat,stop_lon,location_type,parent_station,stop_timezone,platform_code\n" +
			"C,,Central,51.5,-0.1,1,,,\nC1,11,Central,51.5001,-0.1,0,C,,1\nC2,12,Central,51.4999,-0.1,0,C,,2\n" +
			"H,20,Harbour Street,51.51,-0.1,0,,,\nM,30,Market - Bus Bay 1,51.52,-0.1,0,,,\nM2,31,Market - Bus Bay 2,51.5201,-0.1002,0,,,\nE,40,\"End, of Line\",51.53,-0.1,0,,,\nU,50,Unused,51.6,-0.1,0,,,\n",
		"trips.txt": "route_id,service_id,trip_id,trip_headsign,direction_id,shape_id\nT1,ALL,t1,Market,0,s1\nT1,ALL,t2,Market,0,s1\nB7,ALL,b1,,0,\nF,ALL,f1,Island,0,\nN,ALL,n1,End,0,\nX,ALL,x1,,0,\n",
		"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence,pickup_type\n" +
			"t1,08:00:00,08:00:00,C1,1,\nt1,08:10:00,08:11:00,H,2,\nt1,08:20:00,08:20:00,M,3,\n" +
			"t2,09:00:00,09:00:00,C1,1,\nt2,09:10:00,09:11:00,H,2,\nt2,09:20:00,09:20:00,M,3,\n" +
			"b1,10:30:00,10:30:00,E,40,\nb1, 9:30:00, 9:30:00,C2,10,\nb1,,,H,20,\nb1,,,M2,30,1\n" + // out of order, times left out
			"f1,06:00:00,06:00:00,C1,1,\nf1,06:30:00,06:30:00,E,2,\n" +
			"n1,25:10:00,25:10:00,C2,1,\nn1,25:40:00,25:40:00,E,2,\nx1,05:00:00,05:00:00,C1,1,\nx1,05:10:00,05:10:00,E,2,\n",
		"frequencies.txt": "trip_id,start_time,end_time,headway_secs,exact_times\nf1,12:00:00,13:00:00,1200,0\n",
		"shapes.txt":      "shape_id,shape_pt_lat,shape_pt_lon,shape_pt_sequence\ns1,51.52,-0.1,3\ns1,51.5,-0.1,1\ns1,51.51,-0.1,2\n",
	}
}

func d(days int) string { return time.Now().AddDate(0, 0, days).Format(day) }

func writeZip(t *testing.T, files map[string]string) string {
	t.Helper()
	name := filepath.Join(t.TempDir(), "gtfs.zip")
	f, err := os.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	z := zip.NewWriter(f)
	for n, s := range files {
		w, _ := z.Create("export/" + n) // some publishers use a folder
		w.Write([]byte(s))
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	f.Close()
	return name
}

func imported(t *testing.T, files map[string]string, only ...string) (*Feed, Summary) {
	t.Helper()
	out := filepath.Join(t.TempDir(), "feed.db")
	sum, err := Import(ctx, writeZip(t, files), out, only)
	if err != nil {
		t.Fatal(err)
	}
	f, err := Open(out)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	return f, sum
}

func at(t *testing.T, days int, clock string) time.Time {
	t.Helper()
	l, err := time.LoadLocation("Europe/London")
	if err != nil {
		t.Fatal(err)
	}
	n := time.Now().AddDate(0, 0, days)
	c, err := time.Parse("15:04", clock)
	if err != nil {
		t.Fatal(err)
	}
	return time.Date(n.Year(), n.Month(), n.Day(), c.Hour(), c.Minute(), 0, 0, l)
}

func times(t *testing.T, f *Feed, stop string, now time.Time, window time.Duration) []string {
	t.Helper()
	got, err := f.Departures(ctx, stop, now, window)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, x := range got {
		if !x.Depart.Before(now) {
			out = append(out, x.Route.Label()+" "+x.Depart.In(x.Zone).Format("15:04"))
		}
	}
	return out
}

func TestDepartures(t *testing.T) {
	f, sum := imported(t, springfield(), "-99")
	if sum.Routes != 4 || sum.Trips != 5 || sum.Stops != 4 {
		t.Errorf("summary: %+v", sum)
	}
	for _, c := range []struct {
		what, stop, from string
		day              int
		want             []string
	}{
		{"a station has all its platforms' departures", "C", "07:55", 1, []string{"1 08:00", "1 09:00", "7 09:30"}},
		{"a platform leads to its station", "C2", "09:10", 1, []string{"7 09:30"}},
		{"times left out are filled in", "H", "09:15", 1, []string{"7 09:50"}},
		{"bays with one name are one stop; nobody boards at the second, or at the end of the tram", "M2", "07:00", 1, nil},
		{"every so many minutes", "C1", "12:10", 1, []string{"River Ferry 12:20", "River Ferry 12:40"}},
		{"after midnight belongs to the day before", "C", "00:30", 1, []string{"N1 01:10"}},
		{"a day the calendar takes out", "C", "07:55", 3, nil},
		{"and the night after it", "C", "00:30", 4, nil},
	} {
		if got := times(t, f, c.stop, at(t, c.day, c.from), 100*time.Minute); !slices.Equal(got, c.want) {
			t.Errorf("%s: %q, want %q", c.what, got, c.want)
		}
	}
	if s, ok := f.Shown("M2"); !ok || s.Name != "Market" || len(f.Members("M2")) != 2 {
		t.Errorf("merged stop: %+v", s)
	}
	if f.stops[f.stopAt["M2"]].Platform != "Bus Bay 2" {
		t.Errorf("platform: %+v", f.stops[f.stopAt["M2"]])
	}
	if _, err := f.Departures(ctx, "U", time.Now(), time.Hour); err != ErrNotFound {
		t.Errorf("a stop nothing serves: %v", err)
	}
	dirs, lines, err := f.Course(ctx, "T1")
	if err != nil || len(dirs) != 1 || len(dirs[0].Stops) != 3 || dirs[0].Stops[0].Name != "Central" || len(lines) != 1 {
		t.Errorf("course: %+v %v %v", dirs, lines, err)
	}
	if r, _ := f.Route("B7"); r.Color != plainColor[Bus] {
		t.Errorf("white line on a white map: %+v", r)
	}
	run, calls, err := f.FindTrip(ctx, "n1", "", "", at(t, 1, "01:20"))
	if err != nil || run.Date != d(0) || len(calls) != 2 || !calls[1].Last {
		t.Errorf("trip: %+v %v %v", run, calls, err)
	}
}

func TestOnlyWantedRoutes(t *testing.T) {
	f, _ := imported(t, springfield(), "1", "B7")
	if len(f.routes) != 2 {
		t.Errorf("routes: %v", f.routeAt)
	}
}

func TestClocksChange(t *testing.T) {
	f, _ := imported(t, springfield())
	// In 2026 London's clocks go forward on 29 March: 08:00 is still 08:00 there.
	if got := f.serviceStart(time.Date(2026, 3, 29, 0, 0, 0, 0, time.UTC)).Add(8 * time.Hour).In(f.loc).Format("15:04"); got != "08:00" {
		t.Errorf("08:00 became %s", got)
	}
}

func TestRefusesWhatIsNotATimetable(t *testing.T) {
	fails := func(what string, files map[string]string) {
		t.Helper()
		out := filepath.Join(t.TempDir(), "x.db")
		if _, err := Import(ctx, writeZip(t, files), out, nil); err == nil {
			t.Errorf("%s was imported", what)
		} else if _, err := os.Stat(out); err == nil {
			t.Errorf("%s left a file", what)
		}
	}
	x := springfield()
	delete(x, "stop_times.txt")
	fails("a zip without stop times", x)
	x = springfield()
	x["trips.txt"] = "route_id,service_id,trip_id\n"
	fails("an empty timetable", x)
	x = springfield()
	x["stop_times.txt"] = strings.Replace(x["stop_times.txt"], "08:10:00", "eight", 1)
	fails("a bad time", x)
	x = springfield()
	x["agency.txt"] = strings.Replace(x["agency.txt"], "Europe/London", "Europe/Springfield", 1)
	fails("a time zone that doesn't exist", x)
	bad := filepath.Join(t.TempDir(), "bad.zip")
	os.WriteFile(bad, []byte("<html>"), 0o600)
	if _, err := Import(ctx, bad, filepath.Join(t.TempDir(), "x.db"), nil); err == nil {
		t.Error("a web page was imported")
	}
}

func TestDelaysCarryOn(t *testing.T) {
	t0 := time.Unix(1750000000, 0)
	var calls []Call
	for i := range 5 {
		s := t0.Add(time.Duration(i*10) * time.Minute)
		calls = append(calls, Call{Stop: &Stop{ID: string(rune('a' + i))}, Seq: int64(i + 1), Arrive: s, Depart: s.Add(time.Minute)})
	}
	min := func(n int) Moment { return Moment{Delay: n * 60, OK: true} }
	u := TripUpdate{Stops: []StopUpdate{
		{Seq: 2, Stop: "b", Depart: min(5)},
		{Seq: 4, Stop: "d", Skipped: true},
		{Seq: -1, Stop: "e", Arrive: Moment{Time: calls[4].Arrive.Add(2 * time.Minute), OK: true}}}}
	got := u.Apply(calls)
	late := func(i int) time.Duration { return got[i].DepartAt.Sub(calls[i].Depart) }
	if got[0].Live || !got[1].Live || late(1) != 5*time.Minute || late(2) != 5*time.Minute || !got[3].Skipped || late(4) != 1*time.Minute+0 && late(4) != 2*time.Minute {
		t.Errorf("%+v", got)
	}
	early := (&TripUpdate{Stops: []StopUpdate{{Seq: 1, Stop: "a", Arrive: min(-6)}}}).Apply(calls)
	if early[0].DepartAt != calls[0].Depart {
		t.Error("a vehicle waiting at its first stop leaves before its time")
	}
	none := (&TripUpdate{HasDelay: true, Delay: 60, Stops: []StopUpdate{{Seq: 3, Stop: "c", NoData: true}}}).Apply(calls)
	if !none[1].Live || none[2].Live || none[3].Live {
		t.Errorf("no data: %+v", none)
	}
}

func TestStreetsShareTheirLines(t *testing.T) {
	line := func(p ...float64) (l []Point) {
		for i := 0; i < len(p); i += 2 {
			l = append(l, point(p[i], p[i+1]))
		}
		return l
	}
	// Two lines run north, one on each side of a street; the second then turns east. A third
	// has the first one's colour.
	got := bundle([]courseLine{
		{0, "1", line(51.5, -0.1, 51.51, -0.1, 51.52, -0.1)},
		{1, "2", line(51.51, -0.09, 51.51, -0.09995, 51.505, -0.09995, 51.5, -0.09995)},
		{0, "3", line(51.52, -0.1, 51.5, -0.1)},
	}, near)
	two, joined := 0.0, false
	for _, s := range got {
		length := 0.0
		for i := 1; i < len(s.path); i++ {
			length += math.Hypot(float64(s.path[i].Lat-s.path[i-1].Lat), float64(s.path[i].Lon-s.path[i-1].Lon)*0.62) * 0.111
		}
		if len(s.lines) == 2 {
			two += length
			joined = s.lines[0].ink == 0 && slices.Equal(s.lines[0].labels, []string{"1", "3"}) && slices.Equal(s.lines[1].labels, []string{"2"})
		}
		if len(s.lines) > 2 {
			t.Errorf("one colour drawn twice: %+v", s.lines)
		}
	}
	if two < 1000 || two > 1250 || !joined { // half of the 2.2 km north
		t.Errorf("shared street: %.0f m, %+v", two, got)
	}
}

func TestStreetsPointTheSameWay(t *testing.T) {
	line := func(from, to int32, path ...Point) street {
		return street{from: from, to: to, path: path, lines: []bundled{{0, []string{"1"}}, {1, []string{"2"}}}}
	}
	s := []street{line(1, 2, Point{0, 0}, Point{0, 100}), line(3, 2, Point{0, 200}, Point{0, 100}), line(3, 4, Point{0, 200}, Point{0, 300})}
	orient(s)
	if s[0].to != s[1].from || s[1].to != s[2].from {
		if s[0].from != s[1].to || s[1].from != s[2].to {
			t.Errorf("%+v", s)
		}
	}
}

func TestMapTile(t *testing.T) {
	f, _ := imported(t, springfield())
	out := filepath.Join(t.TempDir(), "map.db")
	if err := DrawMap(ctx, out, map[string]*Feed{"spring": f}); err != nil {
		t.Fatal(err)
	}
	m, err := OpenMap(out)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	has := func(id mvt.ID, want string) bool {
		t.Helper()
		b, err := m.Tile(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return strings.Contains(string(b), want)
	}
	z12, z14 := mvt.ID{Z: 12, X: 2046, Y: 1362}, mvt.ID{Z: 14, X: 8187, Y: 5447}
	if !has(z12, "tram") || has(z12, "bus") || !has(z12, "Central") {
		t.Error("zoom 12 has trams and stations with a ferry, but no buses yet")
	}
	if !has(z14, "bus") || !has(z14, "Harbour Street") || !has(z14, "spring") {
		t.Error("zoom 14 has buses and stops")
	}
	if b, err := m.Tile(ctx, mvt.ID{Z: 14}); err != nil || b != nil {
		t.Errorf("an empty tile: %d bytes, %v", len(b), err)
	}
}
