package closures

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"

	"openplaces/internal/fetch"
	"openplaces/internal/routing"
)

// Feed is a road authority's list of closures and works, named by the server's owner.
type Feed struct {
	Format string // a key of formats
	URL    string
	Credit string // shown on the map
	Zone   *time.Location
}

// ParseFeeds reads the setting ROAD_CLOSURE_FEEDS: "format | https address | credit | time zone",
// several separated by semicolons.
func ParseFeeds(s string) ([]Feed, error) {
	var out []Feed
	for _, entry := range strings.Split(s, ";") {
		if strings.TrimSpace(entry) == "" {
			continue
		}
		p := strings.Split(entry, "|")
		if len(p) != 4 {
			return nil, errors.New("each feed needs: format | https address | credit | time zone")
		}
		for i := range p {
			p[i] = strings.TrimSpace(p[i])
		}
		if _, ok := fetch.URL(p[1]); !ok || !strings.HasPrefix(p[1], "https://") {
			return nil, fmt.Errorf("the feed of %q has no proper https address", p[2]) // which may hold a key
		}
		if formats[p[0]] == nil {
			return nil, fmt.Errorf("unknown format %q (known: restrictions-v3, wzdx)", p[0])
		}
		zone, err := time.LoadLocation(p[3])
		if err != nil || p[3] == "" {
			return nil, fmt.Errorf("unknown time zone %q (example: Europe/London)", p[3])
		}
		if p[2] == "" {
			return nil, errors.New("name who publishes the feed; it is shown on the map")
		}
		out = append(out, Feed{p[0], p[1], p[2], zone})
	}
	return out, nil
}

// event is one entry of a feed.
type event struct {
	id, road, from, to, text string
	closed                   bool // fully, for all traffic
	directions               string
	line                     []routing.Point // one point or more
	start, end, updated      time.Time       // zero: not given
	schedule                 schedule
}

// Values of event.directions.
const (
	both    = "both"
	along   = "along" // the direction the line is drawn in
	oneSide = "one"   // which one isn't said
)

var formats = map[string]func([]byte, *time.Location) ([]event, error){"restrictions-v3": parseRestrictions, "wzdx": parseWZDx}

// ---------------------------------------------------------------- when

type span struct{ from, to int } // minutes of the day; to <= from ends on the next day

// schedule says at which hours an event is in force between its start and its end.
type schedule struct {
	unknown bool
	days    *[7][]span // from Sunday; nil means all the time
	zone    *time.Location
}

func (s schedule) now(t time.Time) bool {
	if s.unknown {
		return false
	}
	if s.days == nil {
		return true
	}
	t = t.In(s.zone)
	m, d := t.Hour()*60+t.Minute(), int(t.Weekday())
	for _, x := range s.days[d] {
		if m >= x.from && (m < x.to || x.to <= x.from) {
			return true
		}
	}
	for _, x := range s.days[(d+6)%7] {
		if x.to <= x.from && m < x.to {
			return true
		}
	}
	return false
}

func (s schedule) String() string {
	if s.unknown {
		return "hours not published"
	}
	if s.days == nil {
		return "all day"
	}
	names := []string{"Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"}
	text := func(d int) string {
		var p []string
		for _, x := range s.days[d] {
			p = append(p, fmt.Sprintf("%02d:%02d-%02d:%02d", x.from/60, x.from%60, x.to/60%24, x.to%60))
		}
		return strings.Join(p, ", ")
	}
	var out []string
	for i := 1; i <= 7; { // weeks start on Monday
		a := text(i % 7)
		n := i + 1
		for n <= 7 && text(n%7) == a {
			n++
		}
		if a != "" {
			days := names[i%7]
			if n-1 > i {
				days += "-" + names[(n-1)%7]
			}
			if n-i == 7 {
				days = "daily"
			}
			out = append(out, days+" "+a)
		}
		i = n
	}
	return strings.Join(out, "; ")
}

func parseSpans(s string) ([]span, error) {
	var out []span
	for _, p := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || unicode.IsSpace(r) }) {
		var h1, m1, h2, m2 int
		if n, err := fmt.Sscanf(p, "%d:%d-%d:%d", &h1, &m1, &h2, &m2); n != 4 || err != nil || h1 > 24 || h2 > 24 || m1 > 59 || m2 > 59 || h1 < 0 || h2 < 0 || m1 < 0 || m2 < 0 {
			return nil, errors.New("unreadable hours")
		}
		x := span{h1*60 + m1, h2*60 + m2}
		if x.to == 23*60+59 {
			x.to = 24 * 60
		}
		out = append(out, x)
	}
	return out, nil
}

// ---------------------------------------------------------------- restrictions-v3

// text accepts strings, numbers and null: feeds change their mind about types.
type text string

func (t *text) UnmarshalJSON(b []byte) error {
	var s string
	if json.Unmarshal(b, &s) != nil {
		if s = string(b); s == "null" {
			s = ""
		}
	}
	*t = text(strings.TrimSpace(s))
	return nil
}

func (t text) millis() time.Time {
	n, err := strconv.ParseInt(string(t), 10, 64)
	if err != nil || n <= 0 {
		return time.Time{}
	}
	return time.UnixMilli(n)
}

// parseRestrictions reads the JSON of municipal road-restriction systems with an object
// "Closure" listing entries with geoPolyline, startTime (ms) and hours per weekday.
func parseRestrictions(b []byte, zone *time.Location) ([]event, error) {
	var in struct {
		Closure []struct {
			ID, Road, FromRoad, ToRoad, AtRoad, Type, DirectionsAffected, Description, WorkPeriod, GeoPolyline text
			Latitude, Longitude, StartTime, EndTime, LastUpdated, Expired                                      text
			ScheduleSunday, ScheduleMonday, ScheduleTuesday, ScheduleWednesday, ScheduleThursday               text
			ScheduleFriday, ScheduleSaturday, ScheduleEveryday                                                 text
		}
	}
	if err := json.Unmarshal(b, &in); err != nil {
		return nil, err
	}
	if in.Closure == nil {
		return nil, errors.New(`no "Closure" list`)
	}
	var out []event
	for _, c := range in.Closure {
		if c.ID == "" || c.Expired == "1" || c.StartTime.millis().IsZero() {
			continue
		}
		e := event{id: string(c.ID), road: string(c.Road), from: string(c.FromRoad), to: string(c.ToRoad), text: string(c.Description),
			closed: c.Type == "ROAD_CLOSED", directions: oneSide, start: c.StartTime.millis(), end: c.EndTime.millis(), updated: c.LastUpdated.millis()}
		if c.DirectionsAffected == "BOTH_DIRECTIONS" {
			e.directions = both
		}
		if e.from == "" {
			e.from = string(c.AtRoad)
		}
		if json.Unmarshal([]byte("["+string(c.GeoPolyline)+"]"), &e.line) != nil || len(e.line) == 0 {
			lon, err1 := strconv.ParseFloat(string(c.Longitude), 64)
			lat, err2 := strconv.ParseFloat(string(c.Latitude), 64)
			if err1 != nil || err2 != nil {
				continue
			}
			e.line = []routing.Point{{lon, lat}}
		}
		e.schedule = schedule{zone: zone}
		if c.WorkPeriod != "Continuous" {
			var days [7][]span
			some, bad := false, false
			for i, t := range []text{c.ScheduleSunday, c.ScheduleMonday, c.ScheduleTuesday, c.ScheduleWednesday, c.ScheduleThursday, c.ScheduleFriday, c.ScheduleSaturday} {
				if t == "" {
					t = c.ScheduleEveryday
				}
				var err error
				days[i], err = parseSpans(string(t))
				some, bad = some || len(days[i]) > 0, bad || err != nil
			}
			e.schedule.days, e.schedule.unknown = &days, !some || bad
		}
		out = append(out, e)
	}
	return out, nil
}

// ---------------------------------------------------------------- WZDx

// parseWZDx reads the Work Zone Data Exchange format (version 4), GeoJSON that US road
// authorities publish. Its lines are drawn in the direction of travel.
func parseWZDx(b []byte, zone *time.Location) ([]event, error) {
	var in struct {
		Features []struct {
			ID         text
			Properties struct {
				Core struct {
					Type        string   `json:"event_type"`
					Roads       []string `json:"road_names"`
					Direction   string
					Description string
					Updated     string `json:"update_date"`
				} `json:"core_details"`
				Start  string `json:"start_date"`
				End    string `json:"end_date"`
				Impact string `json:"vehicle_impact"`
				From   string `json:"beginning_cross_street"`
				To     string `json:"ending_cross_street"`
			}
			Geometry struct {
				Type        string
				Coordinates json.RawMessage
			}
		}
	}
	if err := json.Unmarshal(b, &in); err != nil {
		return nil, err
	}
	if in.Features == nil {
		return nil, errors.New("no features")
	}
	date := func(s string) time.Time { t, _ := time.Parse(time.RFC3339, s); return t }
	var out []event
	for _, f := range in.Features {
		p := f.Properties
		if f.ID == "" || p.Core.Type == "detour" || date(p.Start).IsZero() || len(p.Core.Roads) == 0 {
			continue
		}
		e := event{id: string(f.ID), road: p.Core.Roads[0], from: p.From, to: p.To, text: p.Core.Description, directions: along,
			start: date(p.Start), end: date(p.End), updated: date(p.Core.Updated), schedule: schedule{zone: zone}}
		if json.Unmarshal(f.Geometry.Coordinates, &e.line) != nil || len(e.line) == 0 {
			continue
		}
		if f.Geometry.Type == "MultiPoint" { // only its ends: not enough to say which road
			e.line = e.line[:1]
		}
		e.closed = p.Impact == "all-lanes-closed"
		out = append(out, e)
	}
	return out, nil
}
