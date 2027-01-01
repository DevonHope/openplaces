package trips

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"openplaces/internal/routing"
	"openplaces/internal/transit"
)

const (
	timeLimit   = 25 * time.Second // shorter than serve.sh keeps an old planner after switching
	answerLimit = 48 << 20
	atOnce      = 4
	MaxKm       = 1000
	liveSpan    = 3 * time.Hour // live data says nothing about later
	liveWait    = 4 * time.Second

	nearby = 3000 // metres from an end to a stop that counts for it

	walkFar     = 30 * time.Minute // to the first stop and from the last
	walkFarther = 45 * time.Minute // when there is nothing closer
	walkLittle  = 8 * time.Minute  // for people who want to walk less
	bikeFar     = 25 * time.Minute
)

// Planner talks to the planner's container. Which port it answers on is in active.json in dir,
// the folder both share.
type Planner struct {
	dir, host string
	transit   *transit.Service
	relay     *Relay
	http      *http.Client
	slots     chan struct{}

	mu      sync.Mutex
	alive   bool
	checked time.Time
}

func New(dir, host string, src *transit.Service) *Planner {
	return &Planner{dir: dir, host: host, transit: src, relay: NewRelay(src), slots: make(chan struct{}, atOnce), http: &http.Client{
		Transport:     &http.Transport{Proxy: nil, DialContext: (&net.Dialer{Timeout: 2 * time.Second}).DialContext, MaxIdleConnsPerHost: atOnce, IdleConnTimeout: 30 * time.Second},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

// Relay is what the planner asks for live data.
func (p *Planner) Relay() *Relay { return p.relay }

type active struct {
	Set      string
	Port     int
	Instance string
}

func (p *Planner) active() (active, error) {
	var a active
	b, err := os.ReadFile(filepath.Join(p.dir, "active.json"))
	if err == nil {
		err = json.Unmarshal(b, &a)
	}
	if err != nil || a.Port < 1 || a.Port > 65535 || !instanceName.MatchString(a.Instance) {
		return active{}, routing.ErrUnavailable
	}
	return a, nil
}

// Available tells whether the planner answers; the answer is remembered for a moment.
func (p *Planner) Available(ctx context.Context) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if time.Since(p.checked) < 10*time.Second {
		return p.alive
	}
	a, err := p.active()
	if err == nil {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
		_, err = p.get(ctx, a, "/api/v1/health", nil)
	}
	p.alive, p.checked = err == nil, time.Now()
	return p.alive
}

// get never puts what was asked into an error: it says where somebody goes.
func (p *Planner) get(ctx context.Context, a active, path string, q url.Values) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+net.JoinHostPort(p.host, strconv.Itoa(a.Port))+path+"?"+q.Encode(), nil)
	if err != nil {
		return nil, errors.New("bad request to the planner")
	}
	res, err := p.http.Do(req)
	if err != nil {
		return nil, routing.ErrUnavailable
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, answerLimit+1))
	if err != nil || len(b) > answerLimit {
		return nil, routing.ErrUnavailable
	}
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("the planner answered %d", res.StatusCode)
	}
	return b, nil
}

// Request is a trip somebody asks for. The caller checks it.
type Request struct {
	From, To   routing.Stop
	Time       time.Time
	ArriveBy   bool
	Prefer     string // "", "changes" or "walking": less of them
	Wheelchair bool
	Bike       bool   // to the first stop, where it stays
	Page       string // from Answer.Earlier or Later
}

// Page is what a page's name looks like.
var Page = regexp.MustCompile(`^(EARLIER|LATER)\|\d{9,11}$`)

// Answer lists ways to go, by the time they start.
type Answer struct {
	Routes   []routing.Route
	Best     int
	Earlier  string // names the page before, or ""
	Later    string
	LiveAt   *time.Time // when live data was taken into account; nil: planned times only
	Notes    []string   // what somebody should know about this answer
	Timezone string
}

// Ride is what a leg by bus, train and so on has beyond other legs.
type Ride struct {
	Route    transit.Route   `json:"route"`
	Agency   string          `json:"agency"`
	Headsign string          `json:"headsign"`
	Trip     string          `json:"trip"`
	Date     string          `json:"date"`
	Start    string          `json:"start"`
	Live     bool            `json:"live"`
	Stay     bool            `json:"stay,omitempty"` // no change: the vehicle of the leg before goes on as this one
	From     Call            `json:"from"`
	To       Call            `json:"to"`
	Between  []Call          `json:"between"`
	Alerts   []transit.Alert `json:"alerts"`
}

// Call is a stop of a ride. Departure and arrival are the same where only one matters.
type Call struct {
	Stop     transit.StopInfo `json:"stop"`
	Platform string           `json:"platform,omitempty"`
	Planned  string           `json:"planned"`
	Expected *string          `json:"expected"` // null: no live data
	Delay    *int             `json:"delay"`    // seconds
}

// ---------------------------------------------------------------- the planner's answer

type place struct {
	Name               string
	StopID             string `json:"stopId"`
	Lat, Lon           float64
	TZ                 string
	Arrival, Departure time.Time
	ScheduledArrival   time.Time `json:"scheduledArrival"`
	ScheduledDeparture time.Time `json:"scheduledDeparture"`
	Track              string
	ArrivalReason      string `json:"arrivalTimestampReason"`
	DepartureReason    string `json:"departureTimestampReason"`
}

type geometry struct {
	Points    string
	Precision int
}

type leg struct {
	Mode                 string
	From, To             place
	Duration             float64
	StartTime            time.Time `json:"startTime"`
	EndTime              time.Time `json:"endTime"`
	RealTime             bool      `json:"realTime"`
	Distance             float64
	Headsign             string
	RouteID              string   `json:"routeId"`
	RouteColor           string   `json:"routeColor"`
	RouteTextColor       string   `json:"routeTextColor"`
	RouteType            int      `json:"routeType"`
	AgencyName           string   `json:"agencyName"`
	TripID               string   `json:"tripId"`
	Short                string   `json:"routeShortName"`
	Long                 string   `json:"routeLongName"`
	Stops                []place  `json:"intermediateStops"`
	Geometry             geometry `json:"legGeometry"`
	Stay                 bool     `json:"interlineWithPreviousLeg"`
	WheelchairAccessible string   `json:"wheelchairAccessible"`
	Steps                []struct {
		Direction  string `json:"relativeDirection"`
		Distance   float64
		StreetName string `json:"streetName"`
		Polyline   geometry
	}
}

type itinerary struct {
	Duration  float64
	StartTime time.Time `json:"startTime"`
	EndTime   time.Time `json:"endTime"`
	Transfers int
	Legs      []leg
}

// Plan finds ways to go. When there are none, the error says why, as far as can be told.
func (p *Planner) Plan(ctx context.Context, q Request) (Answer, error) {
	ctx, cancel := context.WithTimeout(ctx, timeLimit)
	defer cancel()
	out := Answer{Routes: []routing.Route{}, Notes: []string{}}
	zone, err := p.transit.Zone(ctx, q.From.Lat, q.From.Lon)
	if err != nil {
		return out, err
	}
	out.Timezone = zone.String()
	timetables, _, err := p.transit.Sources(ctx)
	if err != nil {
		return out, err
	}
	select {
	case p.slots <- struct{}{}:
		defer func() { <-p.slots }()
	case <-ctx.Done():
		return out, routing.ErrUnavailable
	}
	a, err := p.active()
	if err != nil {
		return out, err
	}
	if none := p.ended(q, zone, timetables); none != "" {
		return out, routing.NoRoute(none)
	}
	if t := time.Until(q.Time); t > -liveSpan && t < liveSpan {
		if err := p.catchUp(ctx, a, q); err != nil {
			return out, err
		}
	}

	v := url.Values{}
	at := func(s routing.Stop) string { return fmt.Sprintf("%.6f,%.6f", s.Lat, s.Lon) }
	v.Set("fromPlace", at(q.From))
	v.Set("toPlace", at(q.To))
	v.Set("time", q.Time.UTC().Format(time.RFC3339))
	v.Set("arriveBy", strconv.FormatBool(q.ArriveBy))
	v.Set("numItineraries", "5")
	v.Set("maxItineraries", "8")
	v.Set("searchWindow", "1800")
	v.Set("useRoutedTransfers", "true")
	v.Set("maxDirectTime", "3600")
	v.Set("joinInterlinedLegs", "false")
	v.Set("timeout", "15")
	if q.Wheelchair {
		v.Set("pedestrianProfile", "WHEELCHAIR")
	}
	if q.Page != "" {
		v.Set("pageCursor", q.Page)
	}
	reach := []time.Duration{walkFar, walkFarther}
	if q.Prefer == "walking" {
		reach = append([]time.Duration{walkLittle}, reach...)
	}
	if q.Prefer == "changes" {
		v.Set("additionalTransferTime", "3")
	}
	var answer struct {
		Itineraries, Direct []itinerary
		Previous            string `json:"previousPageCursor"`
		Next                string `json:"nextPageCursor"`
	}
	for i, far := range reach {
		seconds := strconv.Itoa(int(far.Seconds()))
		v.Set("maxPreTransitTime", seconds)
		v.Set("maxPostTransitTime", seconds)
		if q.Bike {
			v.Set("preTransitModes", "WALK,BIKE")
			v.Set("maxPreTransitTime", strconv.Itoa(int(max(far, bikeFar).Seconds())))
		}
		b, err := p.get(ctx, a, "/api/v6/plan", v)
		if err != nil {
			return out, err
		}
		answer.Itineraries, answer.Direct = nil, nil
		if err := json.Unmarshal(b, &answer); err != nil {
			return out, fmt.Errorf("the planner's answer: %w", err)
		}
		if len(answer.Itineraries) > 0 {
			if q.Prefer == "walking" && i > 0 {
				out.Notes = append(out.Notes, "There is no way with little walking.")
			}
			break
		}
	}
	list := answer.Itineraries
	if q.Wheelchair {
		list = slices.DeleteFunc(list, func(i itinerary) bool {
			return slices.ContainsFunc(i.Legs, func(l leg) bool { return l.WheelchairAccessible == "NOT_ACCESSIBLE" })
		})
	}
	list = sensible(list)
	if q.Page == "" && len(answer.Direct) > 0 { // walking all the way, if that isn't much slower
		d := answer.Direct[0]
		if !slices.ContainsFunc(list, func(i itinerary) bool { return i.Duration*1.3 < d.Duration }) {
			list = append([]itinerary{d}, list...)
		}
	}
	if q.Prefer == "changes" {
		list = least(list, func(i itinerary) float64 { return float64(i.Transfers) }, 0)
	}
	if q.Prefer == "walking" {
		list = least(list, onFoot, 150)
	}
	if len(list) == 0 {
		if q.Page != "" {
			return out, nil
		}
		return out, routing.NoRoute(p.why(ctx, q, zone))
	}
	if Page.MatchString(answer.Previous) {
		out.Earlier = answer.Previous
	}
	if Page.MatchString(answer.Next) {
		out.Later = answer.Next
	}
	for _, i := range list {
		r, live, err := p.route(i, zone)
		if err != nil {
			return out, err
		}
		if live {
			now := time.Now().UTC().Truncate(time.Second)
			out.LiveAt = &now
		}
		out.Routes = append(out.Routes, r)
	}
	out.Best = best(list, q)
	if q.Page == "" {
		out.Notes = append(append(out.Notes, farOff(q, zone, list[out.Best])...), p.gaps(ctx, q, zone)...)
	}
	if q.Wheelchair {
		out.Notes = append(out.Notes, "Based on what the timetables and the map say about ramps, lifts and steps. That can be incomplete: check with the agency.")
	}
	return out, nil
}

// sensible drops trips nobody would take. The planner offers whatever has fewer changes, even if one
// has to ride a bus back and forth for hours; one that starts no earlier and arrives much sooner beats it.
// So does one that arrives at nearly the same time without hours of waiting on the way.
func sensible(l []itinerary) []itinerary {
	return slices.DeleteFunc(slices.Clone(l), func(i itinerary) bool {
		return slices.ContainsFunc(l, func(j itinerary) bool {
			took, takes := i.EndTime.Sub(i.StartTime), j.EndTime.Sub(j.StartTime)
			sooner := i.EndTime.Sub(j.EndTime)
			return !j.StartTime.Before(i.StartTime) && (sooner > max(30*time.Minute, takes/2) || sooner > -15*time.Minute && took > 2*takes+time.Hour)
		})
	})
}

func onFoot(i itinerary) (m float64) {
	for _, l := range i.Legs {
		if l.Mode == "WALK" {
			m += l.Distance
		}
	}
	return m
}

// least keeps what is within slack of the smallest value.
func least(l []itinerary, value func(itinerary) float64, slack float64) []itinerary {
	low := math.Inf(1)
	for _, i := range l {
		low = min(low, value(i))
	}
	return slices.DeleteFunc(l, func(i itinerary) bool { return value(i) > low+slack })
}

// best weighs time against changes and walking: a change is worth some minutes. When nothing goes
// for hours, time on the way counts as well: nobody leaves the evening before to wait at a stop.
func best(l []itinerary, q Request) int {
	cost := func(i itinerary) float64 {
		late := i.EndTime.Sub(q.Time)
		if q.ArriveBy {
			late = q.Time.Sub(i.StartTime)
		} else if i.StartTime.Sub(q.Time) > longWait {
			late += i.EndTime.Sub(i.StartTime)
		}
		return late.Seconds() + 300*float64(i.Transfers) + onFoot(i)/2
	}
	n := 0
	for i := range l {
		if cost(l[i]) < cost(l[n]) {
			n = i
		}
	}
	return n
}

// catchUp makes sure the planner knows today's delays. The first trip after a quiet time waits a few seconds for them.
func (p *Planner) catchUp(ctx context.Context, a active, q Request) error {
	round, err := p.transit.Want(ctx, transit.Box(q.From.Lat, q.From.Lon, q.To.Lat, q.To.Lon))
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, liveWait)
	defer cancel()
	p.relay.Knows(ctx, a.Instance, round)
	return nil
}

// ended says so when no timetable reaches the day.
func (p *Planner) ended(q Request, zone *time.Location, all []transit.Source) string {
	day, last := q.Time.In(zone).Format(time.DateOnly), ""
	for _, s := range all {
		last = max(last, s.Until)
	}
	if last == "" {
		return "This server has no timetables yet."
	}
	if day > last {
		return "The timetables here end on " + nice(last) + ". They are renewed when the agencies publish new ones."
	}
	if q.Time.Before(time.Now().Add(-24 * time.Hour)) {
		return "That is in the past."
	}
	return ""
}

const longWait = 3 * time.Hour

// farOff says so when the best trip is hours or days away from what was asked.
func farOff(q Request, zone *time.Location, i itinerary) []string {
	const when = "Monday 2 January, 15:04"
	switch {
	case q.ArriveBy && q.Time.Sub(i.EndTime) > longWait:
		return []string{"The best trip known here arrives on " + i.EndTime.In(zone).Format(when) + "."}
	case !q.ArriveBy && i.StartTime.Sub(q.Time) > longWait:
		return []string{"The best trip known here leaves on " + i.StartTime.In(zone).Format(when) + "."}
	}
	return nil
}

// gaps names the agencies at either end whose timetable here doesn't cover the day: without their
// lines a trip can be a strange one.
func (p *Planner) gaps(ctx context.Context, q Request, zone *time.Location) (notes []string) {
	day := q.Time.In(zone).Format(time.DateOnly)
	for _, end := range []routing.Stop{q.From, q.To} {
		near, err := p.transit.Around(ctx, end.Lat, end.Lon, nearby)
		if err != nil {
			return notes
		}
		for _, s := range near {
			if n := missing(s, day) + " Its lines are left out."; missing(s, day) != "" && !slices.Contains(notes, n) {
				notes = append(notes, n)
			}
		}
	}
	return notes
}

// missing says so when a timetable doesn't cover a day.
func missing(s transit.Source, day string) string {
	switch {
	case day < s.From:
		return fmt.Sprintf("The timetable of %s here starts on %s.", s.Agency, nice(s.From))
	case day > s.Until:
		return fmt.Sprintf("The timetable of %s here ends on %s.", s.Agency, nice(s.Until))
	}
	return ""
}

func nice(day string) string {
	t, err := time.Parse(time.DateOnly, day)
	if err != nil {
		return day
	}
	return t.Format("2 January 2006")
}

// why explains an empty answer: no stop near an end, or none with a timetable for the day.
func (p *Planner) why(ctx context.Context, q Request, zone *time.Location) string {
	day := q.Time.In(zone).Format(time.DateOnly)
	for _, end := range []struct {
		what string
		at   routing.Stop
	}{{"the start", q.From}, {"the destination", q.To}} {
		near, err := p.transit.Around(ctx, end.at.Lat, end.at.Lon, nearby)
		if err != nil || len(near) == 0 {
			return "There is no public transport within walking distance of " + end.what + ", as far as the timetables here know."
		}
		if !slices.ContainsFunc(near, func(s transit.Source) bool { return missing(s, day) == "" }) {
			return missing(near[0], day) + " No other serves " + end.what + " on that day."
		}
	}
	if q.Wheelchair {
		return "No step-free way was found, as far as the timetables and the map know."
	}
	return "Nothing goes there around that time. Try another time."
}

// ---------------------------------------------------------------- in our terms

func stamp(t time.Time, zone *time.Location) string { return t.In(zone).Format(time.RFC3339) }

func zoneOf(name string, or *time.Location) *time.Location {
	if name != "" {
		if z, err := time.LoadLocation(name); err == nil {
			return z
		}
	}
	return or
}

func (p *Planner) route(i itinerary, zone *time.Location) (routing.Route, bool, error) {
	changes, walked := i.Transfers, math.Round(onFoot(i))
	out := routing.Route{Duration: math.Round(i.EndTime.Sub(i.StartTime).Seconds()), BBox: [4]float64{180, 90, -180, -90}, Changes: &changes, Walking: &walked, Legs: []routing.Leg{}}
	live := false
	for n, l := range i.Legs {
		if l.Geometry.Precision != 6 {
			return out, false, errors.New("the planner sent a line of another kind")
		}
		line, err := routing.DecodeLine(l.Geometry.Points)
		if err != nil {
			return out, false, err
		}
		if len(line) < 2 {
			line = []routing.Point{{l.From.Lon, l.From.Lat}, {l.To.Lon, l.To.Lat}}
			l.Geometry.Points = routing.EncodeLine(line)
		}
		for _, x := range line {
			out.BBox = [4]float64{min(out.BBox[0], x[0]), min(out.BBox[1], x[1]), max(out.BBox[2], x[0]), max(out.BBox[3], x[1])}
		}
		from, to := zoneOf(l.From.TZ, zone), zoneOf(l.To.TZ, zone)
		leg := routing.Leg{Duration: math.Round(l.EndTime.Sub(l.StartTime).Seconds()), Line: l.Geometry.Points, Steps: []routing.Step{}, Departs: stamp(l.StartTime, from), Arrives: stamp(l.EndTime, to)}
		switch {
		case l.TripID != "":
			leg.Mode, leg.Distance = "transit", math.Round(routing.Length(line))
			leg.Ride = p.ride(l, zone)
			live = live || l.RealTime
		case l.Mode == "WALK" || l.Mode == "BIKE":
			leg.Mode, leg.Distance = strings.ToLower(l.Mode), math.Round(l.Distance)
			if leg.Distance < 1 && n > 0 && n < len(i.Legs)-1 {
				leg.Distance = math.Round(routing.Length(line)) // a change of trains the map has no path for
			}
			leg.Steps = steps(l, line)
		default:
			return out, false, fmt.Errorf("the planner used %q", l.Mode)
		}
		if n == 0 {
			out.Departs = leg.Departs
		}
		out.Arrives = leg.Arrives
		out.Distance += leg.Distance
		out.Legs = append(out.Legs, leg)
	}
	return out, live, nil
}

func (p *Planner) ride(l leg, zone *time.Location) *Ride {
	feed, routeID := split(l.RouteID)
	r := &Ride{Agency: l.AgencyName, Headsign: l.Headsign, Live: l.RealTime, Stay: l.Stay, Between: []Call{}}
	// A trip is named date_start_tag_id.
	if parts := strings.SplitN(l.TripID, "_", 4); len(parts) == 4 {
		r.Date, r.Start, r.Trip = parts[0], parts[1]+":00", parts[3]
	}
	var ok bool
	if r.Route, ok = p.transit.RouteOf(feed, routeID); !ok { // the timetable was renewed since the planner's was built
		r.Route = transit.PlainRoute(feed, routeID, l.Short, l.Long, l.RouteType, l.RouteColor, l.RouteTextColor)
	}
	r.From = p.call(l.From, zone, false)
	r.To = p.call(l.To, zone, true)
	for _, s := range l.Stops {
		r.Between = append(r.Between, p.call(s, zone, false))
	}
	if p.transit.OnlyByTime(feed, r.Trip) {
		r.From.Delay, r.To.Delay = nil, nil
		for i := range r.Between {
			r.Between[i].Delay = nil
		}
	}
	_, a := split(l.From.StopID)
	_, b := split(l.To.StopID)
	r.Alerts = p.transit.Notices(feed, routeID, r.Trip, []string{a, b}, l.StartTime)
	return r
}

func (p *Planner) call(s place, zone *time.Location, arrival bool) Call {
	feed, id := split(s.StopID)
	zone = zoneOf(s.TZ, zone)
	c := Call{}
	var ok bool
	if c.Stop, c.Platform, ok = p.transit.StopOf(feed, id); !ok {
		c.Stop = transit.StopInfo{Feed: feed, ID: id, Name: s.Name, Lat: s.Lat, Lon: s.Lon, Platforms: 1}
	}
	if s.Track != "" {
		c.Platform = s.Track
	}
	planned, expected, why := s.ScheduledDeparture, s.Departure, s.DepartureReason
	if arrival || planned.IsZero() {
		planned, expected, why = s.ScheduledArrival, s.Arrival, s.ArrivalReason
	}
	c.Planned = stamp(planned, zone)
	if why != "" && why != "NO_RT_DATA" && why != "SCHEDULE" {
		e, d := stamp(expected, zone), int(expected.Sub(planned).Seconds())
		c.Expected, c.Delay = &e, &d
	}
	return c
}

var turns = map[string][2]string{"DEPART": {"start", "Start"}, "CONTINUE": {"continue", "Continue"}, "LEFT": {"left", "Turn left"}, "RIGHT": {"right", "Turn right"},
	"SLIGHTLY_LEFT": {"slight-left", "Bear left"}, "SLIGHTLY_RIGHT": {"slight-right", "Bear right"}, "HARD_LEFT": {"sharp-left", "Turn sharply left"}, "HARD_RIGHT": {"sharp-right", "Turn sharply right"},
	"UTURN_LEFT": {"u-turn-left", "Turn back"}, "UTURN_RIGHT": {"u-turn-right", "Turn back"}, "STAIRS": {"steps", "Take the stairs"}, "ELEVATOR": {"elevator", "Take the lift"},
	"CIRCLE_CLOCKWISE": {"roundabout", "Go round"}, "CIRCLE_COUNTERCLOCKWISE": {"roundabout", "Go round"}}

// steps puts the planner's way through the streets into words. Pieces that only go on are joined.
func steps(l leg, line []routing.Point) []routing.Step {
	out := []routing.Step{}
	speed := l.Distance / max(l.EndTime.Sub(l.StartTime).Seconds(), 1)
	at := 0
	for _, s := range l.Steps {
		t, ok := turns[s.Direction]
		if !ok {
			t = turns["CONTINUE"]
		}
		if n := len(out); n > 0 && t[0] == "continue" && out[n-1].Kind != "steps" && out[n-1].Kind != "elevator" && (s.StreetName == "" || slices.Contains(out[n-1].Streets, s.StreetName)) {
			out[n-1].Distance += s.Distance
		} else {
			if n == 0 && t[0] == "continue" {
				t = turns["DEPART"]
			}
			x := routing.Step{Kind: t[0], Text: t[1], Streets: []string{}, Signs: []string{}, Distance: s.Distance, At: at, Lat: line[at][1], Lon: line[at][0]}
			if s.StreetName != "" {
				x.Streets = append(x.Streets, s.StreetName)
				x.Text += map[bool]string{true: " on ", false: " onto "}[t[0] == "start" || t[0] == "continue"] + s.StreetName
			}
			x.Text += "."
			out = append(out, x)
		}
		if part, err := routing.DecodeLine(s.Polyline.Points); err == nil && len(part) > 0 {
			at = min(at+len(part)-1, len(line)-1)
		}
	}
	for i := range out {
		out[i].Distance, out[i].Duration = math.Round(out[i].Distance), math.Round(out[i].Distance/max(speed, 0.1))
	}
	return out
}
