package gtfs

import (
	"math"
	"strings"
	"time"

	"openplaces/internal/wire"
)

// GTFS-Realtime (gtfs.org/realtime): delays, vehicle positions and notices, as protocol buffers.

// Realtime is one message, or several merged.
type Realtime struct {
	At       time.Time // when the publisher made it
	Trips    []TripUpdate
	Vehicles []VehicleAt
	Alerts   []Alert
}

type TripRef struct {
	ID        string
	Route     string
	Date      string // YYYYMMDD
	Start     string
	Direction int
	Status    int
}

// What a message says about a trip as a whole.
const (
	TripScheduled   = 0
	TripAdded       = 1
	TripUnscheduled = 2
	TripCancelled   = 3
	TripDeleted     = 7
	TripNew         = 8
)

type TripUpdate struct {
	TripRef
	Vehicle  string // its label
	Delay    int    // seconds, when HasDelay
	HasDelay bool
	Stops    []StopUpdate
	ByTime   bool // the trip was found by the times (see Feed.ByTime): how late it is means nothing
}

type StopUpdate struct {
	Seq            int64 // -1 when not given
	Stop           string
	Arrive, Depart Moment
	Skipped        bool
	NoData         bool
}

// Moment is a time, a delay, or both.
type Moment struct {
	Time  time.Time
	Delay int
	OK    bool
}

type VehicleAt struct {
	TripRef
	ID, Label string
	Lat, Lon  float64
	Bearing   float64 // -1 when unknown
	Speed     float64 // m/s, -1 when unknown
	At        time.Time
	Stop      string
	Occupancy int // -1 when unknown
	Estimated bool
	due       time.Time // at the next stop, when estimated
}

type Alert struct {
	Title, Text, URL string
	Effect           int
	Active           [][2]time.Time // zero times are open ends; none means always
	About            []Selector
}

// Selector names what an alert is about. All of the parts given must fit.
type Selector struct {
	Agency, Route, Trip, Stop string
	RouteType                 int // -1 when not given
}

// On tells whether the alert holds at a moment.
func (a *Alert) On(t time.Time) bool {
	for _, p := range a.Active {
		if (p[0].IsZero() || !t.Before(p[0])) && (p[1].IsZero() || t.Before(p[1])) {
			return true
		}
	}
	return len(a.Active) == 0
}

const maxEntities = 200000

func unix(v uint64) time.Time {
	if v == 0 || v > 1<<40 {
		return time.Time{}
	}
	return time.Unix(int64(v), 0)
}

func safe(b []byte) string { return strings.ToValidUTF8(string(b), "") }

// ParseRealtime reads a message. Whatever kinds of news it holds are returned.
func ParseRealtime(b []byte) (*Realtime, error) {
	out := &Realtime{}
	n := 0
	m := wire.Message{B: b}
	for m.Next() {
		switch m.Num {
		case 1:
			h := wire.Message{B: m.Sub}
			for h.Next() {
				if h.Num == 3 {
					out.At = unix(h.Val)
				}
			}
		case 2:
			if n++; n > maxEntities {
				return out, nil
			}
			e := wire.Message{B: m.Sub}
			for e.Next() {
				var err error
				switch e.Num {
				case 3:
					err = out.tripUpdate(e.Sub)
				case 4:
					err = out.vehicle(e.Sub)
				case 5:
					err = out.alert(e.Sub)
				}
				if err != nil {
					return nil, err
				}
			}
			if e.Err != nil {
				return nil, e.Err
			}
		}
	}
	return out, m.Err
}

func (t *TripRef) read(b []byte) error {
	m := wire.Message{B: b}
	for m.Next() {
		switch m.Num {
		case 1:
			t.ID = safe(m.Sub)
		case 2:
			t.Start = safe(m.Sub)
			if s, err := clock(t.Start); err == nil {
				t.Start = hms(int64(s))
			}
		case 3:
			t.Date = safe(m.Sub)
		case 4:
			t.Status = int(m.Val)
		case 5:
			t.Route = safe(m.Sub)
		case 6:
			t.Direction = int(m.Val)
		}
	}
	return m.Err
}

func (r *Realtime) tripUpdate(b []byte) error {
	var t TripUpdate
	m := wire.Message{B: b}
	for m.Next() {
		var err error
		switch m.Num {
		case 1:
			err = t.read(m.Sub)
		case 2:
			var s StopUpdate
			s, err = stopUpdate(m.Sub)
			t.Stops = append(t.Stops, s)
		case 3:
			v := wire.Message{B: m.Sub}
			for v.Next() {
				if v.Num == 2 || v.Num == 1 && t.Vehicle == "" {
					t.Vehicle = safe(v.Sub)
				}
			}
			err = v.Err
		case 5:
			t.Delay, t.HasDelay = int(int32(m.Val)), true
		}
		if err != nil {
			return err
		}
	}
	r.Trips = append(r.Trips, t)
	return m.Err
}

func stopUpdate(b []byte) (StopUpdate, error) {
	s := StopUpdate{Seq: -1}
	m := wire.Message{B: b}
	for m.Next() {
		switch m.Num {
		case 1:
			s.Seq = int64(m.Val)
		case 2, 3:
			var x Moment
			e := wire.Message{B: m.Sub}
			for e.Next() {
				switch e.Num {
				case 1:
					x.Delay, x.OK = int(int32(e.Val)), true
				case 2:
					if x.Time = unix(e.Val); !x.Time.IsZero() {
						x.OK = true
					}
				}
			}
			if e.Err != nil {
				return s, e.Err
			}
			if m.Num == 2 {
				s.Arrive = x
			} else {
				s.Depart = x
			}
		case 4:
			s.Stop = safe(m.Sub)
		case 5:
			s.Skipped, s.NoData = m.Val == 1, m.Val == 2
		}
	}
	return s, m.Err
}

func (r *Realtime) vehicle(b []byte) error {
	v := VehicleAt{Bearing: -1, Speed: -1, Occupancy: -1, Lat: math.NaN()}
	m := wire.Message{B: b}
	for m.Next() {
		var err error
		switch m.Num {
		case 1:
			err = v.read(m.Sub)
		case 2:
			p := wire.Message{B: m.Sub}
			for p.Next() {
				switch p.Num {
				case 1:
					v.Lat = p.Float()
				case 2:
					v.Lon = p.Float()
				case 3:
					v.Bearing = p.Float()
				case 5:
					v.Speed = p.Float()
				}
			}
			err = p.Err
		case 5:
			v.At = unix(m.Val)
		case 7:
			v.Stop = safe(m.Sub)
		case 8:
			d := wire.Message{B: m.Sub}
			for d.Next() {
				switch d.Num {
				case 1:
					v.ID = safe(d.Sub)
				case 2:
					v.Label = safe(d.Sub)
				}
			}
			err = d.Err
		case 9:
			v.Occupancy = int(m.Val)
		}
		if err != nil {
			return err
		}
	}
	if math.IsNaN(v.Lat) || math.IsNaN(v.Lon) || math.Abs(v.Lat) > 85 || math.Abs(v.Lon) > 180 || v.Lat == 0 && v.Lon == 0 {
		return m.Err
	}
	if !(v.Bearing >= 0 && v.Bearing <= 360) {
		v.Bearing = -1
	}
	if !(v.Speed >= 0 && v.Speed < 150) {
		v.Speed = -1
	}
	r.Vehicles = append(r.Vehicles, v)
	return m.Err
}

// translated picks English, or else the first language.
func translated(b []byte) string {
	out := ""
	m := wire.Message{B: b}
	for m.Next() {
		if m.Num != 1 {
			continue
		}
		var text, lang string
		t := wire.Message{B: m.Sub}
		for t.Next() {
			switch t.Num {
			case 1:
				text = safe(t.Sub)
			case 2:
				lang = strings.ToLower(safe(t.Sub))
			}
		}
		if strings.HasSuffix(lang, "-html") {
			continue
		}
		if out == "" || strings.HasPrefix(lang, "en") {
			out = text
		}
	}
	if r := []rune(out); len(r) > 2000 {
		out = string(r[:2000]) + "…"
	}
	return strings.TrimSpace(out)
}

func (r *Realtime) alert(b []byte) error {
	var a Alert
	m := wire.Message{B: b}
	for m.Next() {
		switch m.Num {
		case 1:
			var p [2]time.Time
			t := wire.Message{B: m.Sub}
			for t.Next() {
				if t.Num == 1 || t.Num == 2 {
					p[t.Num-1] = unix(t.Val)
				}
			}
			a.Active = append(a.Active, p)
		case 5:
			s := Selector{RouteType: -1}
			t := wire.Message{B: m.Sub}
			for t.Next() {
				switch t.Num {
				case 1:
					s.Agency = safe(t.Sub)
				case 2:
					s.Route = safe(t.Sub)
				case 3:
					s.RouteType = int(t.Val)
				case 4:
					var ref TripRef
					if err := ref.read(t.Sub); err != nil {
						return err
					}
					s.Trip = ref.ID
					if s.Route == "" {
						s.Route = ref.Route
					}
				case 5:
					s.Stop = safe(t.Sub)
				}
			}
			a.About = append(a.About, s)
		case 7:
			a.Effect = int(m.Val)
		case 8:
			a.URL = translated(m.Sub)
		case 10:
			a.Title = translated(m.Sub)
		case 11:
			a.Text = translated(m.Sub)
		}
	}
	if strings.HasPrefix(a.Text, strings.TrimRight(a.Title, " .…")) { // no title, or only the start of the text
		a.Title, a.Text = a.Text, ""
	}
	if a.Title != "" && len(a.About) > 0 {
		r.Alerts = append(r.Alerts, a)
	}
	return m.Err
}

// ---------------------------------------------------------------- applying delays

// Expected is a call with what is known about today.
type Expected struct {
	Call
	Live               bool // the times below come from the vehicle, not the timetable
	ArriveAt, DepartAt time.Time
	Skipped            bool
	Gone               bool // the vehicle has left, ahead of its time
}

// fits tells whether an update is about a call.
func (u *StopUpdate) fits(c *Call) bool {
	return u.Seq >= 0 && u.Seq == c.Seq || u.Seq < 0 && u.Stop == c.Stop.ID
}

// left counts the calls at the start of a trip that its vehicle has left. Publishers just leave
// those out, which would mean "as planned". That can't be when the first stop they do mention is
// reached much sooner than one could get there from the stop before.
func (t *TripUpdate) left(calls []Call) int {
	for i := range calls {
		if t.ByTime && len(t.Stops) > 0 && t.Stops[0].fits(&calls[i]) {
			return i
		}
		for j := range t.Stops {
			u := &t.Stops[j]
			if !u.fits(&calls[i]) || u.NoData || u.Skipped {
				continue
			}
			at, ok := u.Arrive.when(calls[i].Arrive)
			if !ok {
				if at, ok = u.Depart.when(calls[i].Depart); !ok {
					continue
				}
			}
			for n := i - 1; n >= 0; n-- {
				if at.Sub(calls[n].Depart) < calls[i].Arrive.Sub(calls[n].Depart)*6/10 {
					return n + 1
				}
			}
			return 0
		}
	}
	return 0
}

// Apply moves planned calls by what a trip update says. A delay counts for the stops after
// it until the next one, as the specification wants.
func (t *TripUpdate) Apply(calls []Call) []Expected {
	out := make([]Expected, len(calls))
	used, left := 0, t.left(calls)
	var delay time.Duration
	known := t.HasDelay
	if known {
		delay = time.Duration(t.Delay) * time.Second
	}
	for i, c := range calls {
		e := Expected{Call: c, Live: known, ArriveAt: c.Arrive.Add(delay), DepartAt: c.Depart.Add(delay), Gone: i < left}
		for j := used; j < len(t.Stops); j++ {
			u := &t.Stops[j]
			if !u.fits(&c) {
				continue
			}
			used = j + 1
			if u.NoData {
				known, delay = false, 0
				e.Live, e.ArriveAt, e.DepartAt = false, c.Arrive, c.Depart
				break
			}
			if u.Skipped {
				e.Skipped = true
				break
			}
			arrive, ok1 := u.Arrive.when(c.Arrive)
			depart, ok2 := u.Depart.when(c.Depart)
			if !ok1 && !ok2 {
				break
			}
			if !ok1 {
				arrive = c.Arrive.Add(depart.Sub(c.Depart))
				if arrive.After(depart) {
					arrive = depart
				}
			}
			if !ok2 { // a vehicle that is late cuts its wait short, one that is early waits
				depart = arrive
				if depart.Before(c.Depart) {
					depart = c.Depart
				}
			}
			if depart.Before(arrive) {
				depart = arrive
			}
			if i == 0 && depart.Before(c.Depart) { // it is there already, and waits for its time
				depart = c.Depart
			}
			known, delay = true, depart.Sub(c.Depart)
			e.Live, e.ArriveAt, e.DepartAt = true, arrive, depart
			break
		}
		out[i] = e
	}
	return out
}

func (m Moment) when(planned time.Time) (time.Time, bool) {
	if !m.Time.IsZero() {
		return m.Time, true
	}
	return planned.Add(time.Duration(m.Delay) * time.Second), m.OK
}
