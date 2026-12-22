package web

import "testing"

func TestLooks(t *testing.T) {
	ids := func(ls []Look) (s string) {
		for _, l := range ls {
			s += l.ID + " "
		}
		return s
	}
	relief, err := parseTiles(defaultRelief, 512)
	if err != nil || len(relief) != 1 || relief[0].MaxZoom != 12 {
		t.Fatalf("%+v %v", relief, err)
	}
	imagery, err := parseTiles(defaultImagery+"; https://tiles.example.org/{z}/{y}/{x} | City of Springfield | 21 | -0.5,51.3,0.3,51.7", 256)
	if err != nil || len(imagery) != 2 || imagery[1].Bounds == nil || (*imagery[1].Bounds)[3] != 51.7 {
		t.Fatalf("%+v %v", imagery, err)
	}
	all := looks(defaultStyle, relief, imagery)
	if ids(all) != "standard light dark terrain satellite " || all[1].StyleURL != "https://tiles.openfreemap.org/styles/positron" {
		t.Fatalf("%+v", all)
	}
	// Somebody else's style has no sisters, and what is off is not offered.
	if off, err := parseTiles("off", 256); err != nil || ids(looks("https://tiles.example.org/style.json", off, off)) != "standard " {
		t.Fatal(err)
	}
	for _, bad := range []string{"http://tiles.example.org/{z}/{x}/{y} | A | 14", "https://tiles.example.org/{z}/{x} | A | 14", "https://tiles.example.org/{z}/{x}/{y} | A", "https://tiles.example.org/{z}/{x}/{y} | A | far"} {
		if _, err := parseTiles(bad, 256); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}
