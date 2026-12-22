package gtfs

import (
	"context"
	"encoding/binary"
	"time"
)

// EncodeTrips writes trip updates as one GTFS-Realtime message, for a trip planner, and adds what
// a planner would get wrong otherwise. The service day, where the publisher left it out: planners take
// that for today in UTC, which in much of the world is another day for part of it. And
// the stops a vehicle has left ahead of time, so nobody is sent to them.
func (f *Feed) EncodeTrips(ctx context.Context, at time.Time, all []TripUpdate, now time.Time) []byte {
	out := field(nil, 1, number(field(nil, 1, []byte("2.0")), 3, uint64(at.Unix())))
	for i := range all {
		t := &all[i]
		if t.ID == "" || !t.usable() {
			continue
		}
		ref := field(nil, 1, []byte(t.ID))
		if t.Start != "" {
			ref = field(ref, 2, []byte(t.Start))
		}
		date := t.Date
		run, calls, err := f.FindTrip(ctx, t.ID, t.Date, t.Start, now)
		if err == nil {
			date = run.Date
		}
		if date != "" {
			ref = field(ref, 3, []byte(date))
		}
		status := t.Status
		if status == TripDeleted { // the difference is only whether people are told
			status = TripCancelled
		}
		ref = number(ref, 4, uint64(status))
		if t.Route != "" {
			ref = field(ref, 5, []byte(t.Route))
		}
		b := field(nil, 1, ref)
		for _, c := range calls[:t.left(calls)] {
			b = field(b, 2, number(field(number(nil, 1, uint64(c.Seq)), 4, []byte(c.Stop.ID)), 5, 1))
		}
		for _, s := range t.Stops {
			var u []byte
			if s.Seq >= 0 {
				u = number(u, 1, uint64(s.Seq))
			}
			for n, m := range []Moment{s.Arrive, s.Depart} {
				if !m.OK {
					continue
				}
				var e []byte
				if m.Time.IsZero() {
					e = number(e, 1, uint64(int64(m.Delay)))
				} else {
					e = number(e, 2, uint64(m.Time.Unix()))
				}
				u = field(u, 2+n, e)
			}
			if s.Stop != "" {
				u = field(u, 4, []byte(s.Stop))
			}
			if s.Skipped {
				u = number(u, 5, 1)
			} else if s.NoData {
				u = number(u, 5, 2)
			}
			b = field(b, 2, u)
		}
		if t.HasDelay {
			b = number(b, 5, uint64(int64(t.Delay)))
		}
		out = field(out, 2, field(field(nil, 1, []byte(t.ID)), 3, b))
	}
	return out
}

// usable tells whether a planner can place the trip in time: one that isn't in the timetable needs
// times, a delay against nothing means nothing.
func (t *TripUpdate) usable() bool {
	if t.Status == TripScheduled || t.Status == TripCancelled || t.Status == TripDeleted {
		return true
	}
	for _, s := range t.Stops {
		if s.Arrive.OK && s.Arrive.Time.IsZero() || s.Depart.OK && s.Depart.Time.IsZero() {
			return false
		}
	}
	return len(t.Stops) > 0
}

func field(b []byte, n int, data []byte) []byte { // length-delimited protobuf field
	b = binary.AppendUvarint(b, uint64(n<<3|2))
	b = binary.AppendUvarint(b, uint64(len(data)))
	return append(b, data...)
}

func number(b []byte, n int, v uint64) []byte {
	return binary.AppendUvarint(binary.AppendUvarint(b, uint64(n<<3)), v)
}
