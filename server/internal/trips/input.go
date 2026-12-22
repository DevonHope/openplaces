// Package trips plans trips by public transit with MOTIS, a planner that runs in its own
// container (openplaces-trips) without a way to the internet. What it needs comes from here:
// the choice of timetables, and the live data this server already follows.
package trips

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Port is where the planner fetches live data. It is not published, and serves nothing else.
const Port = "8081"

// Timetable is one the planner is to use.
type Timetable struct {
	ID       string
	Version  int64    // changes with its content
	Routes   []string // the owner's choice, as in package transit
	Until    string   // its last day, YYYY-MM-DD
	Realtime bool
}

// The planner joins a timetable's tag and its ids with "_", so a tag can't have one.
func tagOf(id string) string { return strings.ReplaceAll(id, "_", ".") }
func idOf(tag string) string { return strings.ReplaceAll(tag, ".", "_") }

const longest = 180 // days ahead the planner loads

// WriteInput tells the planner's build (deploy/trips/build.sh) what to use: a configuration and,
// for timetables of which only some routes are wanted, a filter. It changes nothing when that is what
// is there already, so the build can see from it whether it has to run. roads names the content of the
// extract. Ended timetables are left out.
func WriteInput(dir, roads string, all []Timetable, now time.Time) (changed bool, err error) {
	today := now.Format(time.DateOnly)
	last := today
	var sets strings.Builder
	files := map[string]string{}
	for _, t := range all {
		if t.Version == 0 || t.Until < today {
			continue
		}
		last = max(last, t.Until)
		tag := tagOf(t.ID)
		fmt.Fprintf(&sets, "    %s: # version %d\n      path: /transit/%s/gtfs.zip\n", tag, t.Version, t.ID)
		if len(t.Routes) > 0 {
			files[tag+".lua"] = filter(t.Routes)
			fmt.Fprintf(&sets, "      script: %s.lua\n", tag)
		}
		if t.Realtime {
			// serve.sh puts the name of the running planner into the address.
			fmt.Fprintf(&sets, "      rt:\n        - url: http://openplaces:%s/live/INSTANCE/%s\n", Port, tag)
		}
	}
	if sets.Len() > 0 {
		until, err := time.Parse(time.DateOnly, last)
		if err != nil {
			return false, err
		}
		// Whole months, or the number would differ every day.
		days := min((int(until.Sub(now).Hours()/24)/30+1)*30+31, longest)
		files["config.yml"] = fmt.Sprintf(config, strings.Join(strings.Fields(roads), " "), days, sets.String())
	}
	input := filepath.Join(dir, "input")
	if same(input, files) {
		return false, nil
	}
	next, err := os.MkdirTemp(dir, "input-*")
	if err != nil {
		return false, err
	}
	defer os.RemoveAll(next)
	if err := os.Chmod(next, 0o755); err != nil {
		return false, err
	}
	for name, s := range files {
		if err := os.WriteFile(filepath.Join(next, name), []byte(s), 0o644); err != nil {
			return false, err
		}
	}
	if err := os.RemoveAll(input); err != nil {
		return false, err
	}
	return true, os.Rename(next, input)
}

func same(dir string, files map[string]string) bool {
	have, err := os.ReadDir(dir)
	if err != nil || len(have) != len(files) {
		return false
	}
	for name, s := range files {
		if b, err := os.ReadFile(filepath.Join(dir, name)); err != nil || string(b) != s {
			return false
		}
	}
	return true
}

// update_interval is short because a request for live data is only answered once there is something new.
const config = `server:
  host: 0.0.0.0
  port: PORT
  n_threads: 4
# %s
osm: roads.osm.pbf
street_routing: true
osr_footpath: true
geocoding: false
reverse_geocoding: false
limits:
  routing_max_timeout_seconds: 20
timetable:
  first_day: TODAY
  num_days: %d
  railviz: false
  with_shapes: true
  update_interval: 1
  http_timeout: 40
  datasets:
%s`

// filter is a script for the planner that keeps the wanted routes, by the same rule as the import (gtfs.Import).
func filter(routes []string) string {
	var in, out []string
	for _, r := range routes {
		if n, minus := strings.CutPrefix(r, "-"); minus {
			out = append(out, luaString(n))
		} else {
			in = append(in, luaString(r))
		}
	}
	set := func(l []string) string {
		s := ""
		for _, x := range l {
			s += "[" + x + "]=true,"
		}
		return "{" + s + "}"
	}
	return fmt.Sprintf(`local only, without, listed = %s, %s, %v
function process_route(r)
  local id, name = r:get_id(), r:get_short_name()
  if without[id] or without[name] then return false end
  return not listed or only[id] == true or only[name] == true
end
`, set(in), set(out), len(in) > 0)
}

// luaString writes every byte that isn't a plain letter or digit as a number, so nothing can end the string.
func luaString(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for i := range len(s) {
		if c := s[i]; c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, `\%03d`, c)
		}
	}
	b.WriteByte('"')
	return b.String()
}
