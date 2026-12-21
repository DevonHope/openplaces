package mobility

import (
	"math"
	"sort"
	"time"

	"openplaces/internal/live"
	"openplaces/internal/store"
)

// Zooms (as MapLibre counts them) from which each station and each vehicle is sent by
// itself; below, those closer together than a marker is wide are summed up.
const (
	stationZoom = 14
	vehicleZoom = 16
	cellSize    = 76.0 // pixels: room for two marks above each other
	middle      = 0.2  // how far a group's mark may be from the middle of its cell, so that neighbours don't touch
)

type Answer struct {
	Loading  bool          `json:"loading"` // more is being fetched; an event follows
	Systems  []SystemBrief `json:"systems"`
	Stations []Station     `json:"stations"`
	Vehicles []Vehicle     `json:"vehicles"`
	Groups   []Group       `json:"groups"`
}

type SystemBrief struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	URL       string    `json:"url,omitempty"`
	Licence   string    `json:"licence,omitempty"`
	UpdatedAt time.Time `json:"updatedAt"`
}

type Station struct {
	System    string         `json:"system"`
	ID        string         `json:"id"`
	Name      string         `json:"name"`
	Lat       float64        `json:"lat"`
	Lon       float64        `json:"lon"`
	Known     bool           `json:"known"` // false: the operator reports no numbers for it
	Vehicles  int            `json:"vehicles"`
	Kinds     map[string]int `json:"kinds"` // the same by kind, without zeros
	Docks     *int           `json:"docks"` // free ones; null: no docks to count
	Renting   bool           `json:"renting"`
	Returning bool           `json:"returning"`
}

func newStation(system string, x station, now *status) Station {
	st := Station{System: system, ID: x.ID, Name: x.Name, Lat: round(x.Lat), Lon: round(x.Lon), Kinds: map[string]int{}}
	if now == nil {
		return st
	}
	st.Known, st.Vehicles, st.Renting, st.Returning = true, now.Vehicles, now.Renting, now.Returned
	for k, n := range now.Kinds {
		if n > 0 {
			st.Kinds[k] = n
		}
	}
	if now.HasDocks {
		st.Docks = &now.Docks
	}
	return st
}

type Vehicle struct {
	System string  `json:"system"`
	ID     string  `json:"id"`
	Kind   string  `json:"kind"`
	Lat    float64 `json:"lat"`
	Lon    float64 `json:"lon"`
}

// Group sums up what can be rented around a point, at stations and parked freely.
type Group struct {
	Lat      float64 `json:"lat"`
	Lon      float64 `json:"lon"`
	Bikes    int     `json:"bikes"` // of any sort
	Scooters int     `json:"scooters"`
	Others   int     `json:"others"`
	Stations int     `json:"stations"`
}

func (g *Group) add(kind string, n int) {
	switch kind {
	case kindBike, kindEBike, kindCargo:
		g.Bikes += n
	case kindScooter:
		g.Scooters += n
	default:
		g.Others += n
	}
}

func round(v float64) float64 { return math.Round(v*1e6) / 1e6 }

// pile is what falls into one cell of the grid.
type pile struct {
	Group
	x, y    float64 // sums, in cells
	count   int
	station *Station
	vehicle *Vehicle
}

func (s *Service) answer(v *live.View, zoom float64) Answer {
	a := Answer{Systems: []SystemBrief{}, Stations: []Station{}, Vehicles: []Vehicle{}, Groups: []Group{}}
	piles := map[[2]int]*pile{}
	cells := 512 * math.Exp2(math.Floor(zoom)) / cellSize // across the world
	pileAt := func(lat, lon float64) *pile {
		x, y := project(lat, lon)
		x, y = x*cells, y*cells
		c := [2]int{int(x), int(y)}
		p := piles[c]
		if p == nil {
			p = &pile{}
			piles[c] = p
		}
		p.x, p.y, p.count = p.x+x, p.y+y, p.count+1
		return p
	}
	inside := func(lat, lon float64) bool {
		return lat >= v.Box.MinLat && lat <= v.Box.MaxLat && lon >= v.Box.MinLon && lon <= v.Box.MaxLon
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	a.Loading = s.catalog == catalogLoading
	for _, m := range s.systems {
		if m.running && !m.loaded {
			a.Loading = true
		}
		if !sees(v, m) {
			continue
		}
		shown := false
		for id, x := range m.stations {
			if !inside(x.Lat, x.Lon) {
				continue
			}
			if m.status[id] == nil && len(m.status) > 0 {
				continue // a car-sharing station, or one that is not in use
			}
			st := newStation(m.SystemID, x, m.status[id])
			shown = true
			if x.Virtual && st.Vehicles == 0 && zoom < vehicleZoom {
				continue // an empty parking spot is only of interest from close by
			}
			// Parking spots are as many and as close together as loose vehicles, so they are summed up like them.
			if zoom >= vehicleZoom || zoom >= stationZoom && !x.Virtual {
				a.Stations = append(a.Stations, st)
			} else {
				p := pileAt(x.Lat, x.Lon)
				p.Stations++
				p.station = &st
				if st.Renting {
					for k, n := range st.Kinds {
						p.add(k, n)
					}
				}
			}
		}
		for _, x := range m.vehicles {
			if !inside(x.Lat, x.Lon) {
				continue
			}
			shown = true
			ve := Vehicle{m.SystemID, x.ID, x.Kind, round(x.Lat), round(x.Lon)}
			if zoom >= vehicleZoom {
				a.Vehicles = append(a.Vehicles, ve)
			} else {
				p := pileAt(x.Lat, x.Lon)
				p.vehicle = &ve
				p.add(x.Kind, 1)
			}
		}
		if shown {
			u := m.info.URL
			if u == "" {
				u = webURL(m.URL)
			}
			a.Systems = append(a.Systems, SystemBrief{m.SystemID, m.Name, u, m.info.Licence, m.at.UTC().Truncate(time.Second)})
		}
	}
	for c, p := range piles {
		switch {
		case p.count == 1 && p.station != nil:
			a.Stations = append(a.Stations, *p.station)
		case p.count == 1:
			a.Vehicles = append(a.Vehicles, *p.vehicle)
		default:
			near := func(sum float64, cell int) float64 {
				mid := float64(cell) + 0.5
				return min(max(sum/float64(p.count), mid-middle), mid+middle) / cells
			}
			lat, lon := unproject(near(p.x, c[0]), near(p.y, c[1]))
			p.Lat, p.Lon = round(lat), round(lon)
			a.Groups = append(a.Groups, p.Group)
		}
	}
	sort.Slice(a.Systems, func(i, j int) bool { return a.Systems[i].Name < a.Systems[j].Name })
	return a
}

// Details is everything known about one station or vehicle.
type Details struct {
	System struct {
		SystemBrief
		Operator   string `json:"operator,omitempty"`
		Credit     string `json:"credit,omitempty"` // to be shown when the operator asks for it
		CreditURL  string `json:"creditUrl,omitempty"`
		AndroidApp string `json:"androidApp,omitempty"`
		IOSApp     string `json:"iosApp,omitempty"`
		Plans      []Plan `json:"plans"`
		MorePlans  int    `json:"morePlans"`
	} `json:"system"`
	Station *StationDetails `json:"station"`
	Vehicle *VehicleDetails `json:"vehicle"`
}

type Rent struct {
	Web     string `json:"web,omitempty"`
	Android string `json:"android,omitempty"`
	IOS     string `json:"ios,omitempty"`
}

type StationDetails struct {
	Station
	Address    string      `json:"address,omitempty"`
	Capacity   int         `json:"capacity,omitempty"`
	Types      []TypeCount `json:"types"`
	ReportedAt *time.Time  `json:"reportedAt"`
	Rent       Rent        `json:"rent"`
}

type TypeCount struct {
	Name  string `json:"name"`
	Kind  string `json:"kind"`
	Count int    `json:"count"`
}

type VehicleDetails struct {
	Vehicle
	Type        string `json:"type,omitempty"`
	RangeMeters int    `json:"rangeMeters,omitempty"`
	Battery     *int   `json:"batteryPercent"`
	Rent        Rent   `json:"rent"`
}

const maxPlans = 12

// Details describes a station, or a vehicle, of a system that somebody watches.
func (s *Service) Details(systemID, stationID, vehicleID string) (Details, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, m := range s.systems {
		if m.SystemID != systemID {
			continue
		}
		var d Details
		preferred := map[string]bool{}
		if x, ok := m.stations[stationID]; stationID != "" && ok {
			sd := StationDetails{Station: newStation(systemID, x, m.status[x.ID]), Address: x.Address, Capacity: x.Capacity, Types: []TypeCount{}, Rent: Rent(x.Links)}
			if now := m.status[x.ID]; now != nil {
				if now.Reported.Year() > 2000 {
					t := now.Reported.UTC()
					sd.ReportedAt = &t
				}
				for id, n := range now.ByType {
					if t := m.types[id]; n > 0 {
						sd.Types = append(sd.Types, TypeCount{t.Name, t.Kind, n})
						preferred[t.Plan] = true
					}
				}
				sort.Slice(sd.Types, func(i, j int) bool {
					a, b := sd.Types[i], sd.Types[j]
					return a.Count > b.Count || a.Count == b.Count && a.Name < b.Name
				})
			}
			d.Station = &sd
		} else if vehicleID != "" {
			for _, x := range m.vehicles {
				if x.ID != vehicleID {
					continue
				}
				t := m.types[x.Type]
				vd := VehicleDetails{Vehicle: Vehicle{systemID, x.ID, x.Kind, x.Lat, x.Lon}, Type: t.Name, RangeMeters: int(min(x.Range, 1e6)), Rent: Rent(x.Links)}
				fuel := x.Fuel
				if fuel == 0 && t.MaxRange > 0 && x.Range > 0 {
					fuel = min(x.Range/t.MaxRange, 1)
				}
				if fuel > 0 {
					p := int(math.Round(fuel * 100))
					vd.Battery = &p
				}
				preferred[t.Plan] = true
				d.Vehicle = &vd
				break
			}
		}
		if d.Station == nil && d.Vehicle == nil {
			continue
		}
		u := m.info.URL
		if u == "" {
			u = webURL(m.URL)
		}
		y := &d.System
		y.SystemBrief = SystemBrief{m.SystemID, m.Name, u, m.info.Licence, m.at.UTC().Truncate(time.Second)}
		y.Operator, y.Credit, y.CreditURL, y.AndroidApp, y.IOSApp = m.info.Operator, m.info.Credit, m.info.CreditURL, m.info.Apps.Android, m.info.Apps.IOS
		y.Plans = []Plan{}
		// The vehicle's own price first; some operators list hundreds, many under one name.
		seen := map[string]bool{}
		for _, own := range []bool{true, false} {
			for _, p := range m.plans {
				if preferred[p.ID] != own || seen[p.Name] {
					continue
				}
				seen[p.Name] = true
				if len(y.Plans) < maxPlans {
					y.Plans = append(y.Plans, p)
				} else {
					y.MorePlans++
				}
			}
		}
		return d, nil
	}
	return Details{}, store.ErrNotFound
}
