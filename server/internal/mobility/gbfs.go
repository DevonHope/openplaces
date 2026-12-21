package mobility

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"openplaces/internal/fetch"
)

// GBFS (gbfs.org) exists in versions 1.x, 2.x and 3.x, and publishers are loose about
// all of them. The types below accept what is found in practice, so one reader does.

// text is a string, a number, or in 3.x a list of translations (English is preferred).
type text string

func (t *text) UnmarshalJSON(b []byte) error {
	var s string
	if json.Unmarshal(b, &s) == nil {
		*t = text(clean(s))
		return nil
	}
	var all []struct{ Text, Language string }
	if json.Unmarshal(b, &all) == nil {
		for i, x := range all {
			if i == 0 || strings.HasPrefix(strings.ToLower(x.Language), "en") {
				*t = text(clean(x.Text))
				if i > 0 {
					break
				}
			}
		}
		return nil
	}
	var n json.Number
	if json.Unmarshal(b, &n) == nil {
		*t = text(n.String())
	}
	return nil
}

func clean(s string) string {
	s = strings.TrimSpace(strings.ToValidUTF8(s, ""))
	if utf8.RuneCountInString(s) > 600 {
		s = string([]rune(s)[:600]) + "…"
	}
	return s
}

// num is a number, or a number in quotes; ok is false when it is missing or null.
type num struct {
	v  float64
	ok bool
}

func (n *num) UnmarshalJSON(b []byte) error {
	v, err := strconv.ParseFloat(strings.Trim(string(b), `"`), 64)
	if err == nil && !math.IsNaN(v) && !math.IsInf(v, 0) {
		*n = num{v, true}
	}
	return nil
}

func (n num) count() int { return int(min(max(n.v, 0), 100000)) }

// flag is true/false, 1/0, or either in quotes.
type flag struct{ v, ok bool }

func (f *flag) UnmarshalJSON(b []byte) error {
	switch strings.ToLower(strings.Trim(string(b), `"`)) {
	case "true", "1":
		*f = flag{true, true}
	case "false", "0":
		*f = flag{false, true}
	}
	return nil
}

func (f flag) or(def bool) bool {
	if f.ok {
		return f.v
	}
	return def
}

// stamp is a time as Unix seconds or RFC 3339.
type stamp struct{ time.Time }

func (t *stamp) UnmarshalJSON(b []byte) error {
	s := strings.Trim(string(b), `"`)
	if n, err := strconv.ParseInt(s, 10, 64); err == nil {
		if n > 1e11 { // milliseconds
			n /= 1000
		}
		t.Time = time.Unix(n, 0)
	} else if x, err := time.Parse(time.RFC3339, s); err == nil {
		t.Time = x
	}
	return nil
}

type envelope struct {
	LastUpdated stamp           `json:"last_updated"`
	TTL         num             `json:"ttl"`
	Data        json.RawMessage `json:"data"`
}

func open(b []byte, data any) (envelope, error) {
	var e envelope
	if err := json.Unmarshal(b, &e); err != nil {
		return e, err
	}
	if len(e.Data) == 0 {
		return e, errors.New("no data in the feed")
	}
	return e, json.Unmarshal(e.Data, data)
}

// parseFeeds reads gbfs.json into feed name -> address. Before 3.0 feeds are grouped by language.
func parseFeeds(b []byte) (map[string]string, error) {
	type list struct{ Feeds []struct{ Name, URL string } }
	var direct list
	if _, err := open(b, &direct); err != nil {
		return nil, err
	}
	if direct.Feeds == nil {
		var byLang map[string]list
		if _, err := open(b, &byLang); err != nil {
			return nil, err
		}
		langs := make([]string, 0, len(byLang))
		for l := range byLang {
			langs = append(langs, l)
		}
		sort.Slice(langs, func(i, j int) bool {
			ei, ej := strings.HasPrefix(langs[i], "en"), strings.HasPrefix(langs[j], "en")
			return ei && !ej || ei == ej && langs[i] < langs[j]
		})
		if len(langs) > 0 {
			direct = byLang[langs[0]]
		}
	}
	out := map[string]string{}
	for _, f := range direct.Feeds {
		if u, ok := fetch.URL(f.URL); ok {
			out[f.Name] = u
		}
	}
	if len(out) == 0 {
		return nil, errors.New("no feeds listed")
	}
	return out, nil
}

// Kinds of vehicle shown. Shared cars are a different thing and are left out.
const (
	kindBike    = "bike"
	kindEBike   = "ebike"
	kindCargo   = "cargo"
	kindScooter = "scooter"
	kindMoped   = "moped"
	kindOther   = "other"
	kindCar     = ""
)

type vehicleType struct {
	Name     string
	Kind     string
	MaxRange float64
	Plan     string
}

func parseTypes(b []byte) (map[string]vehicleType, error) {
	var d struct {
		Types []struct {
			ID         text   `json:"vehicle_type_id"`
			Form       string `json:"form_factor"`
			Propulsion string `json:"propulsion_type"`
			Name       text   `json:"name"`
			MaxRange   num    `json:"max_range_meters"`
			Plan       text   `json:"default_pricing_plan_id"`
		} `json:"vehicle_types"`
	}
	if _, err := open(b, &d); err != nil {
		return nil, err
	}
	out := map[string]vehicleType{}
	for _, t := range d.Types {
		v := vehicleType{Name: string(t.Name), MaxRange: t.MaxRange.v, Plan: string(t.Plan), Kind: kindOther}
		switch t.Form {
		case "bicycle":
			v.Kind = kindEBike
			if t.Propulsion == "human" || t.Propulsion == "" {
				v.Kind = kindBike
			}
		case "cargo_bicycle":
			v.Kind = kindCargo
		case "scooter", "scooter_standing", "scooter_seated":
			v.Kind = kindScooter
		case "moped":
			v.Kind = kindMoped
		case "car":
			v.Kind = kindCar
		}
		out[string(t.ID)] = v
	}
	return out, nil
}

// Plan is one price, as the operator describes it.
type Plan struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Price       string `json:"price"` // "CAD 7", "EUR 1 + 0.25/min"
	URL         string `json:"url,omitempty"`
}

func parsePlans(b []byte) ([]Plan, error) {
	type step struct{ Start, Rate, Interval num }
	var d struct {
		Plans []struct {
			ID          text   `json:"plan_id"`
			Name        text   `json:"name"`
			Description text   `json:"description"`
			Currency    text   `json:"currency"`
			Price       num    `json:"price"`
			URL         string `json:"url"`
			PerMin      []step `json:"per_min_pricing"`
			PerKm       []step `json:"per_km_pricing"`
		} `json:"plans"`
	}
	if _, err := open(b, &d); err != nil {
		return nil, err
	}
	money := func(v float64) string { return strconv.FormatFloat(math.Round(v*1000)/1000, 'f', -1, 64) }
	out := []Plan{}
	for _, p := range d.Plans {
		price := string(p.Currency) + " " + money(p.Price.v)
		for _, part := range []struct {
			unit  string
			steps []step
		}{{"min", p.PerMin}, {"km", p.PerKm}} {
			if len(part.steps) == 0 {
				continue
			}
			s := part.steps[0]
			per := part.unit
			if s.Interval.v > 1 {
				per = money(s.Interval.v) + " " + per
			}
			price += " + " + money(s.Rate.v) + "/" + per
			if s.Start.v > 0 {
				price += fmt.Sprintf(" after %s %s", money(s.Start.v), part.unit)
			}
		}
		out = append(out, Plan{string(p.ID), string(p.Name), string(p.Description), strings.TrimSpace(price), webURL(p.URL)})
	}
	return out, nil
}

// webURL lets only ordinary web links through to people's browsers.
func webURL(s string) string {
	u, err := url.Parse(strings.TrimSpace(s))
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || len(s) > 2000 {
		return ""
	}
	return u.String()
}

// links are the ways to rent: an ordinary web page, or the operator's app.
type links struct{ Web, Android, IOS string }

func (l links) valid() links { return links{webURL(l.Web), webURL(l.Android), webURL(l.IOS)} }

type sysInfo struct {
	Operator, URL, Licence, Credit, CreditURL string
	Apps                                      links
}

func parseInfo(b []byte) (sysInfo, error) {
	var d struct {
		Operator    text   `json:"operator"`
		URL         string `json:"url"`
		LicenseID   text   `json:"license_id"`
		LicenseURL  string `json:"license_url"`
		Attribution text   `json:"attribution_organization_name"`
		AttrURL     string `json:"attribution_url"`
		Apps        struct {
			Android struct {
				Store string `json:"store_uri"`
			} `json:"android"`
			IOS struct {
				Store string `json:"store_uri"`
			} `json:"ios"`
		} `json:"rental_apps"`
	}
	if _, err := open(b, &d); err != nil {
		return sysInfo{}, err
	}
	i := sysInfo{Operator: string(d.Operator), URL: webURL(d.URL), Licence: webURL(d.LicenseURL), Credit: string(d.Attribution),
		CreditURL: webURL(d.AttrURL), Apps: links{Android: d.Apps.Android.Store, IOS: d.Apps.IOS.Store}.valid()}
	if i.Licence == "" && d.LicenseID != "" {
		i.Licence = "https://spdx.org/licenses/" + url.PathEscape(string(d.LicenseID)) + ".html"
	}
	return i, nil
}

type station struct {
	ID, Name, Address string
	Lat, Lon          float64
	Capacity          int
	Virtual           bool // a marked parking spot, no docks
	Links             links
}

func parseStations(b []byte) ([]station, error) {
	var d struct {
		Stations []struct {
			ID       text  `json:"station_id"`
			Name     text  `json:"name"`
			Address  text  `json:"address"`
			Lat      num   `json:"lat"`
			Lon      num   `json:"lon"`
			Capacity num   `json:"capacity"`
			Virtual  flag  `json:"is_virtual_station"`
			Links    links `json:"rental_uris"`
		} `json:"stations"`
	}
	if _, err := open(b, &d); err != nil {
		return nil, err
	}
	out := make([]station, 0, len(d.Stations))
	for _, s := range d.Stations {
		if s.ID == "" || !s.Lat.ok || !s.Lon.ok || !validPoint(s.Lat.v, s.Lon.v) {
			continue
		}
		x := station{string(s.ID), string(s.Name), string(s.Address), s.Lat.v, s.Lon.v, s.Capacity.count(), s.Virtual.v, s.Links.valid()}
		if x.Address == x.Name {
			x.Address = ""
		}
		out = append(out, x)
	}
	return out, nil
}

// status is what a station has right now.
type status struct {
	Kinds             map[string]int // vehicles by kind; no entry for cars
	ByType            map[string]int // by vehicle type id
	Vehicles          int
	Docks             int
	HasDocks          bool // false: the station has no docks to count
	Renting, Returned bool
	Reported          time.Time
}

func (s *status) same(o *status) bool {
	if s == nil || o == nil {
		return s == o
	}
	return s.Vehicles == o.Vehicles && s.Docks == o.Docks && s.Renting == o.Renting && s.Returned == o.Returned &&
		s.Kinds[kindEBike] == o.Kinds[kindEBike]
}

func parseStatus(b []byte, types map[string]vehicleType) (map[string]*status, envelope, error) {
	var d struct {
		Stations []struct {
			ID        text             `json:"station_id"`
			Bikes     num              `json:"num_bikes_available"`
			Vehicles  num              `json:"num_vehicles_available"`
			EBikes    num              `json:"num_ebikes_available"` // before vehicle types existed
			BikeTypes []map[string]num `json:"num_bikes_available_types"`
			Docks     num              `json:"num_docks_available"`
			Installed flag             `json:"is_installed"`
			Renting   flag             `json:"is_renting"`
			Returning flag             `json:"is_returning"`
			Reported  stamp            `json:"last_reported"`
			Types     []struct {
				ID    text `json:"vehicle_type_id"`
				Count num  `json:"count"`
			} `json:"vehicle_types_available"`
		} `json:"stations"`
	}
	e, err := open(b, &d)
	if err != nil {
		return nil, e, err
	}
	out := make(map[string]*status, len(d.Stations))
	for _, s := range d.Stations {
		there := s.Installed.or(true)
		x := &status{Kinds: map[string]int{}, ByType: map[string]int{}, Docks: s.Docks.count(), HasDocks: s.Docks.ok,
			Renting: there && s.Renting.or(true), Returned: there && s.Returning.or(true), Reported: s.Reported.Time}
		total := s.Vehicles.count()
		if !s.Vehicles.ok {
			total = s.Bikes.count()
		}
		if len(s.Types) > 0 {
			listed, cars, onlyCars := 0, 0, true
			for _, t := range s.Types {
				vt, known := types[string(t.ID)]
				if !known {
					vt.Kind = kindBike
				}
				listed += t.Count.count()
				if vt.Kind == kindCar {
					cars += t.Count.count()
					continue
				}
				onlyCars = false
				x.Kinds[vt.Kind] += t.Count.count()
				x.ByType[string(t.ID)] += t.Count.count()
			}
			if onlyCars {
				continue // a car-sharing station
			}
			// Some feeds list only a part of their vehicles by type.
			x.Vehicles = max(total-cars, listed-cars)
		} else {
			x.Vehicles = total
			e := s.EBikes.count()
			for _, m := range s.BikeTypes {
				e += m["ebike"].count()
			}
			e = min(e, total)
			x.Kinds[kindEBike], x.Kinds[kindBike] = e, total-e
		}
		out[string(s.ID)] = x
	}
	return out, e, nil
}

// vehicle is a bike or scooter parked by itself, not at a station.
type vehicle struct {
	ID, Kind, Type string
	Lat, Lon       float64
	Range          float64 // metres left, 0 when unknown
	Fuel           float64 // 0-1 battery, 0 when unknown
	Links          links
}

func parseVehicles(b []byte, types map[string]vehicleType, stations map[string]station) ([]vehicle, envelope, error) {
	type rec struct {
		BikeID    text  `json:"bike_id"`
		VehicleID text  `json:"vehicle_id"`
		Lat       num   `json:"lat"`
		Lon       num   `json:"lon"`
		Reserved  flag  `json:"is_reserved"`
		Disabled  flag  `json:"is_disabled"`
		Type      text  `json:"vehicle_type_id"`
		Station   text  `json:"station_id"`
		Range     num   `json:"current_range_meters"`
		Fuel      num   `json:"current_fuel_percent"`
		Links     links `json:"rental_uris"`
	}
	var d struct{ Bikes, Vehicles []rec }
	e, err := open(b, &d)
	if err != nil {
		return nil, e, err
	}
	out := []vehicle{}
	for _, v := range append(d.Vehicles, d.Bikes...) {
		if v.Reserved.v || v.Disabled.v || !v.Lat.ok || !v.Lon.ok || !validPoint(v.Lat.v, v.Lon.v) {
			continue
		}
		if _, docked := stations[string(v.Station)]; docked { // counted at its station
			continue
		}
		t, known := types[string(v.Type)]
		if !known {
			t.Kind = kindBike // 1.x feeds don't say; it was made for bikes
		}
		if t.Kind == kindCar {
			continue
		}
		id := string(v.VehicleID)
		if id == "" {
			id = string(v.BikeID)
		}
		out = append(out, vehicle{id, t.Kind, string(v.Type), v.Lat.v, v.Lon.v, max(v.Range.v, 0), min(max(v.Fuel.v, 0), 1), v.Links.valid()})
	}
	return out, e, nil
}

// parseZones returns the corners of the geofencing zones, for systems that have
// neither stations nor a free vehicle at the moment.
func parseZones(b []byte) ([][2]float64, error) {
	var d struct {
		Zones struct {
			Features []struct {
				Geometry struct{ Coordinates any }
			}
		} `json:"geofencing_zones"`
	}
	if _, err := open(b, &d); err != nil {
		return nil, err
	}
	var out [][2]float64
	var walk func(any)
	walk = func(v any) {
		l, _ := v.([]any)
		if len(l) >= 2 {
			lon, ok1 := l[0].(float64)
			lat, ok2 := l[1].(float64)
			if ok1 && ok2 {
				if validPoint(lat, lon) {
					out = append(out, [2]float64{lat, lon})
				}
				return
			}
		}
		for _, x := range l {
			walk(x)
		}
	}
	for _, f := range d.Zones.Features {
		walk(f.Geometry.Coordinates)
	}
	return out, nil
}
