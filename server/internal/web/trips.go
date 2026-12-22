package web

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"slices"
	"time"

	"openplaces/internal/closures"
	"openplaces/internal/routing"
	"openplaces/internal/trips"
)

// plannerHost is the trip planner's container on the network it shares with this server alone.
const plannerHost = "openplaces-trips"

// LiveFeeds is served on a port of its own, which only the trip planner uses.
func (s *Server) LiveFeeds() http.Handler { return s.planner.Relay().Handler() }

// transitIn is what a trip by public transit has beyond other directions.
type transitIn struct {
	Time       string // RFC 3339, or without an offset: the time on the clocks where the trip starts
	ArriveBy   bool
	Prefer     string
	Wheelchair bool
	BikeToStop bool
	Page       string
}

// transitRequest checks what a client asked for.
func (s *Server) transitRequest(ctx context.Context, in tripIn, stops []routing.Stop) (q trips.Request, bad string, err error) {
	if len(stops) != 2 {
		return q, "by public transit, plan from one place to another, without stops between", nil
	}
	q = trips.Request{From: stops[0], To: stops[1], Time: time.Now(), ArriveBy: in.ArriveBy, Prefer: in.Prefer, Wheelchair: in.Wheelchair, Bike: in.BikeToStop, Page: in.Page}
	if in.Prefer != "" && in.Prefer != "changes" && in.Prefer != "walking" {
		return q, "prefer must be changes or walking", nil
	}
	if in.Wheelchair && in.BikeToStop {
		return q, "wheelchair and bikeToStop don't go together", nil
	}
	if in.Page != "" && !trips.Page.MatchString(in.Page) {
		return q, "page must come from an earlier answer", nil
	}
	if in.Time == "" {
		if in.ArriveBy {
			return q, "arriveBy needs a time", nil
		}
		return q, "", nil
	}
	if q.Time, err = time.Parse(time.RFC3339, in.Time); err == nil {
		return q, "", nil
	}
	zone, err := s.transit.Zone(ctx, stops[0].Lat, stops[0].Lon)
	if err != nil {
		return q, "", err
	}
	for _, layout := range []string{"2006-01-02T15:04", "2006-01-02T15:04:05"} {
		if q.Time, err = time.ParseInLocation(layout, in.Time, zone); err == nil {
			return q, "", nil
		}
	}
	return q, "time must look like 2026-12-31T08:30 or 2026-12-31T08:30:00Z", nil
}

func (s *Server) planTransit(w http.ResponseWriter, r *http.Request, in tripIn, stops []routing.Stop) {
	q, bad, err := s.transitRequest(r.Context(), in, stops)
	if err != nil {
		serverError(w, err)
		return
	}
	if bad != "" {
		jsonError(w, http.StatusBadRequest, bad)
		return
	}
	if !s.planner.Available(r.Context()) {
		jsonError(w, http.StatusServiceUnavailable, "trips by public transit can't be planned right now")
		return
	}
	a, err := s.planner.Plan(r.Context(), q)
	var none routing.NoRoute
	switch {
	case r.Context().Err() != nil:
		return
	case errors.As(err, &none):
		jsonError(w, http.StatusUnprocessableEntity, none.Error())
		return
	case err != nil:
		log.Printf("directions: transit: %v", err)
		jsonError(w, http.StatusServiceUnavailable, "trips by public transit can't be planned right now")
		return
	}
	out := make([]routeOut, len(a.Routes))
	credits := []string{"© OpenStreetMap contributors"}
	for i := range a.Routes {
		out[i] = routeOut{a.Routes[i], "none", []closures.Closure{}, []closures.Closure{}}
		for _, l := range a.Routes[i].Legs {
			if x, ok := l.Ride.(*trips.Ride); ok && !slices.Contains(credits, "Timetable: "+x.Agency) {
				credits = append(credits, "Timetable: "+x.Agency)
			}
		}
	}
	page := func(p string) any {
		if p == "" {
			return nil
		}
		return p
	}
	sendLarge(w, r, map[string]any{"mode": in.Mode, "language": "en-US", "points": stops, "routes": out, "credits": credits, "best": a.Best,
		"earlier": page(a.Earlier), "later": page(a.Later), "timezone": a.Timezone, "liveAt": a.LiveAt, "notes": a.Notes})
}

// modes lists the ways of travelling this server can plan now.
func (s *Server) modes(ctx context.Context) []string {
	var out []string
	if s.router.Available(ctx) {
		out = append(out, "car", "bike", "walk")
	}
	if s.planner.Available(ctx) {
		out = append(out, "transit")
	}
	return out
}

func tooFar(km float64) string {
	return fmt.Sprintf("that is too far; at most %.0f km as the crow flies for this mode", km)
}
