package gtfs

import (
	"encoding/binary"
	"math"
	"testing"
	"time"
)

type msg []byte

func (m msg) num(f int, v uint64) msg {
	return binary.AppendUvarint(binary.AppendUvarint(m, uint64(f)<<3), v)
}
func (m msg) sub(f int, b []byte) msg {
	return append(binary.AppendUvarint(binary.AppendUvarint(m, uint64(f)<<3|2), uint64(len(b))), b...)
}
func (m msg) float(f int, v float32) msg {
	return binary.LittleEndian.AppendUint32(binary.AppendUvarint(m, uint64(f)<<3|5), math.Float32bits(v))
}

func text(s string) []byte { return msg{}.sub(1, msg{}.sub(1, []byte(s)).sub(2, []byte("en"))) }

func example() []byte {
	early := int64(-90)
	trip := msg{}.sub(1, []byte("t1")).sub(2, []byte("8:00:00")).sub(3, []byte("20261221")).sub(5, []byte("T1"))
	return msg{}.sub(1, msg{}.sub(1, []byte("2.0")).num(3, 1750000000)).
		sub(2, msg{}.sub(1, []byte("a")).sub(3, msg{}.sub(1, trip).sub(2, msg{}.num(1, 2).sub(3, msg{}.num(1, uint64(early))).sub(4, []byte("H"))))).
		sub(2, msg{}.sub(4, msg{}.sub(1, trip).sub(2, msg{}.float(1, 51.5).float(2, -0.1).float(3, 90)).num(5, 1750000001).sub(8, msg{}.sub(1, []byte("v9")).sub(2, []byte("909"))))).
		sub(2, msg{}.sub(4, msg{}.sub(2, msg{}.float(1, 0).float(2, 0)))).
		sub(2, msg{}.sub(5, msg{}.sub(1, msg{}.num(1, 1750000000).num(2, 1750003600)).sub(5, msg{}.sub(2, []byte("T1"))).sub(10, text("Works at the harb…")).sub(11, text("Works at the harbour until noon."))))
}

func TestParseRealtime(t *testing.T) {
	r, err := ParseRealtime(example())
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Trips) != 1 || r.Trips[0].Start != "08:00:00" || r.Trips[0].Stops[0].Depart.Delay != -90 || r.Trips[0].Stops[0].Stop != "H" {
		t.Errorf("trip: %+v", r.Trips)
	}
	if len(r.Vehicles) != 1 || r.Vehicles[0].Label != "909" || r.Vehicles[0].Bearing != 90 || r.Vehicles[0].TripRef.ID != "t1" {
		t.Errorf("vehicles, without the one at 0,0: %+v", r.Vehicles)
	}
	if len(r.Alerts) != 1 || r.Alerts[0].Title != "Works at the harbour until noon." || !r.Alerts[0].On(time.Unix(1750000100, 0)) || r.Alerts[0].On(time.Unix(1750009999, 0)) {
		t.Errorf("alerts: %+v", r.Alerts)
	}
}

func TestDamagedRealtime(t *testing.T) { // must never panic
	good := example()
	for i := range good {
		ParseRealtime(good[:i])
		bad := append([]byte{}, good...)
		bad[i] ^= 0x55
		ParseRealtime(bad)
	}
}

func TestStopsLeftAheadOfTime(t *testing.T) {
	t0 := time.Unix(1750000000, 0)
	var calls []Call
	for i := range 4 {
		s := t0.Add(time.Duration(i*10) * time.Minute)
		calls = append(calls, Call{Stop: &Stop{ID: string(rune('a' + i))}, Seq: int64(i + 1), Arrive: s, Depart: s})
	}
	at := func(m int) TripUpdate {
		return TripUpdate{Stops: []StopUpdate{{Seq: 3, Stop: "c", Arrive: Moment{Time: t0.Add(time.Duration(m) * time.Minute), OK: true}}}}
	}
	for minutes, want := range map[int]int{12: 2, 20: 0, 30: 0, 5: 2} { // c is planned after 20
		u := at(minutes)
		if got := u.left(calls); got != want {
			t.Errorf("at the third stop after %d minutes: left %d stops, want %d", minutes, got, want)
		}
	}
	u := at(12)
	if e := u.Apply(calls); !e[1].Gone || e[2].Gone || !e[2].Live {
		t.Errorf("%+v", e)
	}
}

func TestEncodeForAPlanner(t *testing.T) {
	f, _ := imported(t, springfield())
	now := at(t, 1, "01:20") // the night trip of the day before
	b := f.EncodeTrips(ctx, now, []TripUpdate{
		{TripRef: TripRef{ID: "n1"}, Stops: []StopUpdate{{Seq: 2, Stop: "E", Arrive: Moment{Delay: -60, OK: true}}}},
		{TripRef: TripRef{ID: "gone", Status: TripCancelled}},
		{TripRef: TripRef{ID: "extra", Status: TripUnscheduled}, Stops: []StopUpdate{{Seq: 1, Stop: "E", Arrive: Moment{Delay: 60, OK: true}}}},
	}, now)
	r, err := ParseRealtime(b)
	if err != nil || len(r.Trips) != 2 {
		t.Fatalf("%+v %v", r, err)
	}
	if x := r.Trips[0]; x.Date != d(0) || len(x.Stops) != 1 || x.Stops[0].Arrive.Delay != -60 {
		t.Errorf("the day is missing or wrong: %+v", x)
	}
	if r.Trips[1].Status != TripCancelled {
		t.Errorf("%+v", r.Trips[1])
	}
}
