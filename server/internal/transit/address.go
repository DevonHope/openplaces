package transit

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"openplaces/internal/fetch"
	"openplaces/internal/gtfs"
)

// Address is where to get live data, as the owner wrote it.
type Address struct {
	URL    string // {name} stands for the setting of that name: a key
	ByTime bool   // written as #by-time at the end: its trip ids are wrong, its times right
}

const byTime = "#by-time"

func ParseAddress(s string) Address {
	u, ok := strings.CutSuffix(s, byTime)
	return Address{URL: u, ByTime: ok}
}

var blank = regexp.MustCompile(`\{([a-z0-9_]{1,60})\}`)

// Check tells what is wrong with an address.
func (a Address) Check() error {
	bare := blank.ReplaceAllString(a.URL, "x")
	if _, ok := fetch.URL(bare); !ok || strings.ContainsAny(bare, "{}#") {
		return fmt.Errorf("%s is not an https address (with %s or a {setting}, if need be)", a.URL, byTime)
	}
	return nil
}

// Keys are the names of the settings the address needs.
func (a Address) Keys() []string {
	var out []string
	for _, m := range blank.FindAllStringSubmatch(a.URL, -1) {
		out = append(out, m[1])
	}
	return out
}

var errNoKey = errors.New("no key yet")

// get asks for a message; nil when it has not changed. Errors never show the address, which can hold a key.
func (a Address) get(ctx context.Context, f *fetch.Fetcher, setting func(context.Context, string) (string, error), head map[string]string) (*gtfs.Realtime, http.Header, error) {
	full := a.URL
	for _, name := range a.Keys() {
		v, err := setting(ctx, name)
		if err != nil {
			return nil, nil, err
		}
		if v == "" {
			return nil, nil, fmt.Errorf("%w: the setting %s is empty", errNoKey, name)
		}
		full = strings.ReplaceAll(full, "{"+name+"}", url.QueryEscape(v))
	}
	host, _, _ := strings.Cut(strings.TrimPrefix(a.URL, "https://"), "/")
	res, err := f.Request(ctx, full, head)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return nil, nil, fmt.Errorf("%s: %w", host, err)
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusNotModified {
		return nil, res.Header, nil
	}
	b, err := fetch.ReadAll(res.Body, liveLimit)
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %w", host, err)
	}
	msg, err := gtfs.ParseRealtime(b)
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %w", host, err)
	}
	if msg.At.IsZero() || time.Until(msg.At) > time.Minute {
		msg.At = time.Now()
	}
	return msg, res.Header, nil
}

// Try asks an address once and tells what it is good for with a timetable. An admin can try a key with it
// before it is saved: setting returns the value to use.
func (a Address) Try(ctx context.Context, f *fetch.Fetcher, data *gtfs.Feed, setting func(context.Context, string) (string, error)) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	msg, _, err := a.get(ctx, f, setting, nil)
	if err != nil {
		return "", err
	}
	now := time.Now()
	out := []string{fmt.Sprintf("made %s ago", now.Sub(msg.At).Round(time.Second))}
	if n := len(msg.Trips); n > 0 {
		known := 0
		for _, t := range msg.Trips {
			if _, _, ok := data.TripRoute(ctx, t.ID); ok {
				known++
			}
		}
		out = append(out, fmt.Sprintf("%d trips, %d of them in the timetable", n, known))
	}
	if a.ByTime && len(msg.Trips) > 0 {
		trips, vehicles, _, err := data.ByTime(ctx, msg.At, msg.Trips, nil, now)
		if err != nil {
			return "", err
		}
		count := map[int]int{}
		for _, t := range trips {
			count[t.Status]++
		}
		out = append(out, fmt.Sprintf("by time: %d matched, %d extra, %d planned ones not running, %d vehicles placed", count[gtfs.TripScheduled], count[gtfs.TripNew], count[gtfs.TripDeleted], len(vehicles)))
	}
	if n := len(msg.Vehicles); n > 0 {
		known := 0
		for _, v := range msg.Vehicles {
			_, _, ok := data.TripRoute(ctx, v.TripRef.ID)
			if !ok {
				_, ok = data.Route(v.Route)
			}
			if ok {
				known++
			}
		}
		out = append(out, fmt.Sprintf("%d vehicles, %d of them on its lines", n, known))
	}
	if n := len(msg.Alerts); n > 0 {
		known := 0
		for _, x := range msg.Alerts {
			for _, s := range x.About {
				_, line := data.Route(s.Route)
				_, stop := data.Shown(s.Stop)
				if line || stop || s.Route == "" && s.Stop == "" {
					known++
					break
				}
			}
		}
		out = append(out, fmt.Sprintf("%d notices, %d of them about it", n, known))
	}
	if len(out) == 1 {
		out = append(out, "nothing in it now")
	}
	return strings.Join(out, "; "), nil
}
