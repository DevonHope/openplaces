package transit

import (
	"context"
	"time"

	"openplaces/internal/gtfs"
	"openplaces/internal/store"
)

// What a trip planner's answers are filled in with, so that a trip shows the same names,
// colours and notices as the map and its stops.

// Around lists the timetables with a stop within so many metres of a point.
func (s *Service) Around(ctx context.Context, lat, lon, reach float64) ([]Source, error) {
	if err := s.current(ctx); err != nil {
		return nil, err
	}
	s.mu.Lock()
	m := s.drawn
	s.mu.Unlock()
	if m == nil {
		return nil, nil
	}
	ids, err := m.FeedsNear(ctx, lat, lon, reach)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Source
	for _, id := range ids {
		if f := s.feeds[id]; f != nil {
			out = append(out, f.source())
		}
	}
	return out, nil
}

// Zone is the time zone at a point: that of the smallest timetable around it, or else of the first.
func (s *Service) Zone(ctx context.Context, lat, lon float64) (*time.Location, error) {
	if err := s.current(ctx); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	const margin = 0.3 // degrees; people start a bit outside too
	best, size := time.UTC, 0.0
	for _, id := range s.order {
		f := s.feeds[id]
		b := f.sum
		if best == time.UTC {
			best = f.data.Zone()
		}
		if lon < b.MinLon-margin || lon > b.MaxLon+margin || lat < b.MinLat-margin || lat > b.MaxLat+margin {
			continue
		}
		if a := (b.MaxLon - b.MinLon) * (b.MaxLat - b.MinLat); size == 0 || a < size {
			best, size = f.data.Zone(), a
		}
	}
	return best, nil
}

// StopOf names a stop as the map does, with its platform.
func (s *Service) StopOf(feed, id string) (stop StopInfo, platform string, ok bool) {
	f := s.open(feed)
	if f == nil {
		return StopInfo{}, "", false
	}
	shown, ok := f.data.Shown(id)
	if !ok {
		return StopInfo{}, "", false
	}
	return info(feed, f.data, shown), f.data.Platform(id), true
}

// RouteOf describes a route.
func (s *Service) RouteOf(feed, id string) (Route, bool) {
	if f := s.open(feed); f != nil {
		if r, ok := f.data.Route(id); ok {
			return routeOf(feed, r), true
		}
	}
	return Route{}, false
}

// PlainRoute describes a route the open timetable doesn't have, from what somebody else knows of it.
func PlainRoute(feed, id, short, long string, routeType int, color, text string) Route {
	r := gtfs.Route{ID: id, Short: short, Long: long, Kind: gtfs.KindOf(routeType)}
	r.Color, r.TextColor = gtfs.Colors(r.Kind, color, text)
	return routeOf(feed, &r)
}

// open returns a copy: its fields may be replaced at any time.
func (s *Service) open(id string) *feed {
	s.mu.Lock()
	defer s.mu.Unlock()
	if f := s.feeds[id]; f != nil {
		c := *f
		return &c
	}
	return nil
}

// OnlyByTime tells whether a run was matched to its trip by the times, so that nobody knows how late it is.
func (s *Service) OnlyByTime(feed, trip string) bool {
	f := s.open(feed)
	return f != nil && f.now != nil && f.now.byID[trip] != nil && f.now.byID[trip].ByTime
}

// Notices lists what the agency says about a ride: its trip, its route, and the stops where one gets on and off.
func (s *Service) Notices(feed, route, trip string, stops []string, at time.Time) []Alert {
	f := s.open(feed)
	if f == nil {
		return []Alert{}
	}
	ends := map[string]bool{}
	for _, id := range stops {
		for _, m := range f.data.Members(id) {
			ends[m] = true
		}
	}
	return f.now.alertsFor(at, func(x gtfs.Selector) bool {
		return trip != "" && x.Trip == trip
	}, func(x gtfs.Selector) bool {
		return x.Trip == "" && ends[x.Stop] && (x.Route == "" || x.Route == route)
	}, func(x gtfs.Selector) bool {
		return x.Trip == "" && x.Stop == "" && x.Route == route
	})
}

// Box is the area of a trip between two points.
func Box(aLat, aLon, bLat, bLon float64) store.BBox {
	return store.BBox{MinLon: min(aLon, bLon), MinLat: min(aLat, bLat), MaxLon: max(aLon, bLon), MaxLat: max(aLat, bLat)}
}
