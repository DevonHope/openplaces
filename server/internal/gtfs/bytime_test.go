package gtfs

import (
	"fmt"
	"math"
	"testing"
	"time"
)

// metro is a line of four stops, north from A to D, with a train every five minutes from 11:00 to 13:00 that takes
// four minutes to each stop, and back.
func metro() map[string]string {
	trips, times := "route_id,service_id,trip_id,direction_id,shape_id\n", "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n"
	for m := 11 * 60; m < 13*60; m += 5 {
		for dir, stops := range []string{"ABCD", "DCBA"} {
			id := fmt.Sprintf("%c%02d%02d", "ns"[dir], m/60, m%60)
			trips += fmt.Sprintf("M,ALL,%s,%d,%c\n", id, dir, "ns"[dir])
			for i, s := range stops {
				t := fmt.Sprintf("%02d:%02d:00", (m+4*i)/60, (m+4*i)%60)
				times += fmt.Sprintf("%s,%s,%s,%c%d,%d\n", id, t, t, s, dir+1, i+1)
			}
		}
	}
	stops := "stop_id,stop_name,stop_lat,stop_lon\n"
	for i, s := range "ABCD" {
		stops += fmt.Sprintf("%c1,%c,%.2f,-0.1\n%c2,%c,%.2f,-0.1\n", s, s, 51.5+float64(i)/100, s, s, 51.5+float64(i)/100)
	}
	return map[string]string{
		"agency.txt":     "agency_name,agency_url,agency_timezone\nSpringfield Metro,https://example.org,Europe/London\n",
		"routes.txt":     "route_id,route_short_name,route_type\nM,M,1\n",
		"calendar.txt":   "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\nALL,1,1,1,1,1,1,1," + d(-10) + "," + d(60) + "\n",
		"stops.txt":      stops,
		"trips.txt":      trips,
		"stop_times.txt": times,
		"shapes.txt":     "shape_id,shape_pt_lat,shape_pt_lon,shape_pt_sequence\nn,51.5,-0.1,1\nn,51.53,-0.1,2\ns,51.53,-0.1,1\ns,51.5,-0.1,2\n",
	}
}

// reported is a train that comes to its stops so many minutes after now.
func reported(now time.Time, vehicle, trip string, due ...any) TripUpdate {
	t := TripUpdate{TripRef: TripRef{ID: trip, Route: "M"}, Vehicle: vehicle}
	for i := 0; i < len(due); i += 2 {
		m := Moment{Time: now.Add(time.Duration(due[i+1].(float64) * float64(time.Minute))), OK: true}
		t.Stops = append(t.Stops, StopUpdate{Seq: 99, Stop: due[i].(string), Arrive: m})
	}
	return t
}

func TestByTime(t *testing.T) {
	f, _ := imported(t, metro())
	now := at(t, 1, "12:00")
	// Under way northbound at 12:00 are n1150 (due at D 12:02), n1155 (at C 12:03) and n1200 (leaving A).
	all := []TripUpdate{
		reported(now, "7", "n1230", "D1", 8.0, "C1", 4.0),                  // n1155, a minute late, under another trip's name
		reported(now, "8", "gone", "D1", 1.5),                              // n1150, half a minute early, under a name nobody knows
		reported(now, "9", "s1145", "C2", 2.0, "B2", 6.0, "A2", 10.0),      // s1200, two minutes early
		reported(now, "6", "n1100", "B1", -40000.0, "C1", -39990.0),        // left over from another day
		reported(now, "5", "n1100", "A1", 0.0, "B1", 4.0),                  // n1200
		reported(now, "4", "n1100", "A1", 0.2),                             // stands by behind it
		{TripRef: TripRef{ID: "n1200", Route: "M", Status: TripCancelled}}, // names a trip, so it can't be believed either
	}
	got, where, named, err := f.ByTime(ctx, now, all, nil, now)
	if err != nil {
		t.Fatal(err)
	}
	by := map[string]TripUpdate{}
	for _, u := range got {
		by[u.Vehicle+u.ID] = u
		if !u.ByTime {
			t.Errorf("%s isn't marked", u.ID)
		}
	}
	for _, want := range []string{"7n1155", "8n1150", "5n1200", "9s1200"} {
		if _, ok := by[want]; !ok {
			t.Errorf("no %s in %v", want, by)
		}
	}
	if len(got) != 4 {
		t.Errorf("%d runs", len(got))
	}
	u := by["7n1155"]
	_, calls, err := f.FindTrip(ctx, u.ID, u.Date, u.Start, now)
	if err != nil {
		t.Fatal(err)
	}
	e := u.Apply(calls)
	if !e[1].Gone || e[2].Gone || !e[2].DepartAt.Equal(now.Add(4*time.Minute)) || !e[3].ArriveAt.Equal(now.Add(8*time.Minute)) {
		t.Errorf("applied: %+v", e)
	}
	// Train 7 needs 4 of the 4 minutes from B to C, so it is at B; 8 needs 1.5 from C to D.
	at := map[string]VehicleAt{}
	for _, v := range where {
		at[v.ID] = v
	}
	if v := at["7"]; math.Abs(v.Lat-51.51) > 1e-5 || !v.Estimated || v.ID != "7" || v.TripRef.ID != "n1155" {
		t.Errorf("train 7: %+v", v)
	}
	if v := at["8"]; math.Abs(v.Lat-(51.53-0.01*1.5/4)) > 1e-5 || v.Bearing != 0 {
		t.Errorf("train 8: %+v", v)
	}
	if v := at["9"]; v.Bearing != 180 || math.Abs(v.Lat-51.525) > 1e-5 {
		t.Errorf("train 9: %+v", v)
	}
	if len(where) != 4 {
		t.Errorf("%d trains placed", len(where))
	}

	// Later 7 is so late that n1200 would be a bit closer. It keeps its name.
	now = now.Add(4 * time.Minute)
	got, _, _, err = f.ByTime(ctx, now, []TripUpdate{reported(now, "7", "", "C1", 2.0)}, named, now)
	if err != nil || len(got) == 0 || got[0].ID != "n1155" {
		t.Errorf("renamed: %+v, %v", got, err)
	}
}

func TestByTimeFindsWhatDoesNotRun(t *testing.T) {
	f, _ := imported(t, metro())
	now := at(t, 1, "12:00")
	// n1155 doesn't run: nobody comes to C at 12:03. And at 10:30 a train runs before the timetable starts.
	got, _, _, err := f.ByTime(ctx, now, []TripUpdate{reported(now, "8", "", "D1", 2.0), reported(now, "5", "", "A1", 0.0, "B1", 4.0)}, nil, now)
	if err != nil {
		t.Fatal(err)
	}
	status := map[string]int{}
	for _, u := range got {
		status[u.ID] = u.Status
	}
	if len(status) != 3 || status["n1155"] != TripDeleted || status["n1150"] != TripScheduled || status["n1200"] != TripScheduled {
		t.Errorf("%v", status)
	}
	early := at(t, 1, "10:30")
	got, _, _, err = f.ByTime(ctx, early, []TripUpdate{reported(early, "3", "z", "B1", 1.0, "C1", 6.0)}, nil, early)
	if err != nil || len(got) != 1 {
		t.Fatalf("%+v, %v", got, err)
	}
	u := got[0]
	if u.Status != TripNew || len(u.Stops) != 3 || u.Stops[0].Stop != "B1" || !u.Stops[2].Arrive.Time.Equal(early.Add(10*time.Minute)) {
		t.Errorf("an extra run: %+v", u)
	}
}
