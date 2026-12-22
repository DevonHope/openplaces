package web

import (
	"strings"
	"testing"
)

func TestTransitTripInput(t *testing.T) {
	s, h := setup(t)
	s.trips = newLimiter(1, 1000)
	const two = `{"mode":"transit","points":[{"lat":51.5,"lon":-0.12},{"lat":51.6,"lon":-0.12}]`
	for body, want := range map[string]struct {
		code int
		text string
	}{
		two + `}`: {503, "public transit"}, // all is well, but there is no planner
		two + `,"time":"2026-12-31T08:30","arriveBy":true,"prefer":"walking","wheelchair":true}`: {503, ""},
		two + `,"time":"2026-12-31T08:30:00+01:00","page":"LATER|1797901440","bikeToStop":true}`: {503, ""},
		two + `,"time":"tomorrow"}`:                   {400, "time must"},
		two + `,"arriveBy":true}`:                     {400, "needs a time"},
		two + `,"prefer":"speed"}`:                    {400, "prefer"},
		two + `,"page":"LATER|1&x=y"}`:                {400, "page"},
		two + `,"wheelchair":true,"bikeToStop":true}`: {400, "together"},
		`{"mode":"transit","points":[{"lat":51.5,"lon":-0.12},{"lat":51.55,"lon":-0.12},{"lat":51.6,"lon":-0.12}]}`: {400, "without stops between"},
		`{"mode":"transit","points":[{"lat":51.5,"lon":-0.12},{"lat":65,"lon":30}]}`:                                {400, "too far"},
	} {
		if w := post(h, "/web/api/v1/directions", "alice", body); w.Code != want.code || !strings.Contains(w.Body.String(), want.text) {
			t.Errorf("%s: %d %s", body, w.Code, w.Body)
		}
	}
}
