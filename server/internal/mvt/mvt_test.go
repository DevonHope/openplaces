package mvt

import "testing"

func TestGeometry(t *testing.T) {
	type at struct{ x, y int }
	p := func(x, y int) at { return at{x, y} }
	j := Join([][]at{{p(0, 0), p(1, 0)}, {p(2, 0), p(1, 0)}, {p(2, 0), p(3, 0)}, {p(3, 0), p(4, 1)}, {p(3, 0), p(4, -1)}})
	if len(j) != 3 || len(j[0]) != 4 {
		t.Errorf("join: %v", j)
	}
	if l := Join([][]at{{p(0, 0), p(1, 0), p(0, 0)}}); len(l) != 1 { // a loop ends where it starts
		t.Errorf("loop: %v", l)
	}
	if s := Simplify([]Pt{{0, 0}, {5, 0.1}, {10, 0}, {10, 10}}, 1); len(s) != 3 {
		t.Errorf("simplify: %v", s)
	}
	c := clip([]Pt{{-1000, 10}, {100, 10}, {5000, 10}, {5000, 20}, {100, 20}})
	if len(c) != 2 || c[0][0].X != -Buffer || c[0][len(c[0])-1].X != Extent+Buffer || c[1][0].Y != 20 {
		t.Errorf("clip: %v", c)
	}
}
