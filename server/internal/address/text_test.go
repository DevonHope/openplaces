package address

import "testing"

func TestNamesInDifferentSpellingsAreOne(t *testing.T) {
	for _, same := range [][]string{
		{"Example Street West", "EXAMPLE ST W", "Example St. W.", "example str west"},
		{"St. Clair Avenue East", "Saint Clair Ave E", "ST CLAIR AVE E"},
		{"Highway 7", "7 HWY", "Hwy 7", "HIGHWAY 7"},
		{"County Road 11", "County 11 RD", "COUNTY RD 11", "Cty Rd 11"},
		{"Fifth Avenue", "5th Ave", "5TH AV"},
		{"Thirty Ninth St", "39th Street", "Thirty-Ninth St"},
		{"rue Principale", "Principale St", "Rue Principale"},
		{"King's Mill Road", "Kings Mill Rd"},
		{"The Esplanade", "Esplanade"},
		{"Chemin de la Montagne", "Montagne Rd"},
		{"Moore’s Beach Rd", "MOORES BEACH RD"},
	} {
		want := ParseName(same[0]).Key()
		for _, s := range same[1:] {
			if got := ParseName(s).Key(); got != want {
				t.Errorf("%q is %q, %q is %q", same[0], want, s, got)
			}
		}
	}
	for _, other := range [][2]string{{"Example St", "Example Ave"}, {"King St W", "King St E"}, {"King St", "King St W"}, {"North Shore Rd", "Shore Rd"}} {
		if ParseName(other[0]).Key() == ParseName(other[1]).Key() {
			t.Errorf("%v must differ", other)
		}
	}
}

func TestNumbers(t *testing.T) {
	for in, want := range map[string]string{"12": "12", "12a": "12A", "12 1/2": "12 1/2", "12½": "12 1/2", "1315.0": "1315", " 7 B": "7B"} {
		if n, ok := ParseNumber(in); !ok || n.String() != want {
			t.Errorf("%q: %v %v", in, n, ok)
		}
	}
	for _, in := range []string{"", "0", "A", "12-14", "12345678", "1.5"} {
		if n, ok := ParseNumber(in); ok {
			t.Errorf("%q read as %v", in, n)
		}
	}
	if got := parseNumbers("12-16A;20"); len(got) != 3 || got[1].String() != "16A" {
		t.Errorf("%v", got)
	}
}

func TestWriting(t *testing.T) {
	for in, want := range map[string]string{"EXAMPLE STREET WEST": "Example St W", "Example Street": "Example St", "Avenue Road": "Avenue Rd", "MOORE'S BEACH RD": "Moore's Beach Rd",
		"O'CONNOR ST": "O'Connor St", "Street": "Street", "13th Avenue": "13th Ave", "7 HWY": "Hwy 7", "County 11 RD": "County Rd 11", "16TH AVE": "16th Ave", "5 Line": "5 Line"} {
		if got := short(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
	if got := tidyCity("former Springfield"); got != "Springfield" {
		t.Error(got)
	}
	if got := showPostcode("AB12CD"); got != "AB1 2CD" {
		t.Error(got)
	}
	if got := showPostcode("K1A0B1"); got != "K1A 0B1" {
		t.Error(got)
	}
	if got := showPostcode("90210"); got != "90210" {
		t.Error(got)
	}
}
