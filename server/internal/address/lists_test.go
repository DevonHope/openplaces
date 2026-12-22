package address

import (
	"archive/zip"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func write(t *testing.T, name, text string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if strings.HasSuffix(name, ".zip") {
		f, err := os.Create(p)
		if err != nil {
			t.Fatal(err)
		}
		z := zip.NewWriter(f)
		w, _ := z.Create("list.csv")
		w.Write([]byte(text))
		z.Close()
		f.Close()
		return p
	}
	if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func read(t *testing.T, path string, l Layout) []Record {
	t.Helper()
	var out []Record
	if _, err := readList(ctx, path, l, func(r *Record) { out = append(out, *r) }); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestReadAnyCSV(t *testing.T) {
	cols, err := ParseColumns("number=LO,suffix=SUF,numberto=HI,street=FULL,locality=TOWN,geometry=geom")
	if err != nil {
		t.Fatal(err)
	}
	p := write(t, "a.csv", "\ufeffLO,SUF,HI,FULL,TOWN,KIND,geom\n"+
		`12,A,None,Example St,former Springfield,x,"{""coordinates"": [[-0.12, 51.5]], ""type"": ""MultiPoint""}"`+"\n"+
		`20,None,24,Example St,Oldtown,x,POINT (-0.13 51.51)`+"\n"+
		`99,None,,Example St,Oldtown,skip,POINT (-0.13 51.51)`+"\n"+
		`,None,,Example St,Oldtown,x,POINT (-0.13 51.51)`+"\n")
	got := read(t, p, Layout{Format: "csv", Columns: cols, City: "Greater Springfield", Region: "ex", Where: map[string]string{"kind": "x"}})
	if len(got) != 3 || got[0].Number.String() != "12A" || got[0].Locality != "Springfield" || got[0].City != "Greater Springfield" || got[0].Region != "EX" ||
		got[0].Lat != 51.5 || got[0].Lon != -0.12 || got[2].Number.N != 24 {
		t.Errorf("%+v", got)
	}
	if _, err := readList(ctx, p, Layout{Format: "nar"}, nil); err == nil || !strings.Contains(err.Error(), "CIVIC_NO") {
		t.Errorf("a wrong format must be named: %v", err)
	}
	box := [4]float64{-0.125, 51, 0, 52}
	if got := read(t, p, Layout{Format: "csv", Columns: cols, Box: &box}); len(got) != 1 {
		t.Errorf("box: %+v", got)
	}
	if _, err := ParseColumns("number=A,street=B"); err == nil {
		t.Error("columns without a position")
	}
}

func TestReadRegister(t *testing.T) {
	p := write(t, "r.zip", "APT_NO_LABEL,CIVIC_NO,CIVIC_NO_SUFFIX,OFFICIAL_STREET_NAME,OFFICIAL_STREET_TYPE,OFFICIAL_STREET_DIR,CSD_ENG_NAME,MAIL_MUN_NAME,MAIL_PROV_ABVN,MAIL_POSTAL_CODE,BG_LATITUDE,BG_LONGITUDE,BF_REPPOINT_X,BF_REPPOINT_Y\n"+
		"3,12.0,1/2,Example,ST,W,Springfield / Ville,OLDTOWN,EX,A1A 1A1,51.5,-0.12,,\n"+
		",14.0,,Example,ST,W,Springfield,OLDTOWN,EX,A1A1A1,,,7469387.577484,1183475.909409\n")
	got := read(t, p, Layout{Format: "nar"})
	if len(got) != 2 || got[0].Number.String() != "12 1/2" || got[0].Street != "Example ST W" || got[0].City != "Springfield" || got[0].Locality != "Oldtown" || got[0].Postcode != "A1A1A1" || got[0].Block {
		t.Fatalf("%+v", got)
	}
	if !got[1].Block {
		t.Error("the position of a block taken for a building's")
	}
	// The register gives this building in both ways.
	if lat, lon := fromLambert(7469376.5205, 1183499.7976); math.Abs(lat-45.364382) > 2e-6 || math.Abs(lon+75.742465) > 2e-6 {
		t.Errorf("map coordinates: %v %v", lat, lon)
	}
}

func TestReadOpenAddresses(t *testing.T) {
	p := write(t, "o.geojson", `{"type":"Feature","properties":{"hash":"1","number":"7","street":"MILL RD","unit":"","city":"SPRINGFIELD","district":"","region":"","postcode":"AB1 2CD","id":""},"geometry":{"type":"Point","coordinates":[-0.1,51.5]}}`+"\n")
	if got := read(t, p, Layout{Format: "openaddresses"}); len(got) != 1 || got[0].Locality != "Springfield" || got[0].Lat != 51.5 || got[0].Postcode != "AB12CD" {
		t.Errorf("%+v", got)
	}
	p = write(t, "o.csv", "LON,LAT,NUMBER,STREET,UNIT,CITY,DISTRICT,REGION,POSTCODE,ID,HASH\n-0.1,51.5,7,MILL RD,,SPRINGFIELD,,EX,AB1 2CD,,\n")
	if got := read(t, p, Layout{Format: "openaddresses"}); len(got) != 1 || got[0].Region != "EX" {
		t.Errorf("%+v", got)
	}
}

func TestRecordsReadBack(t *testing.T) {
	p := filepath.Join(t.TempDir(), "x.gz")
	w, err := newRecordWriter(p)
	if err != nil {
		t.Fatal(err)
	}
	in := []Record{{Number: Number{12, "A"}, Street: "Example St", Locality: "Oldtown", City: "Springfield", Region: "EX", Postcode: "AB12CD", Lat: 51.5, Lon: -0.12, Block: true},
		{kind: isCrossing, Street: "Example St", Street2: "Mill Rd", Lat: -33.5, Lon: 151.2}, {kind: isPlace, Street: "Oldtown", Locality: "town", Lat: 1, Lon: 2}}
	for i := range in {
		w.put(&in[i])
	}
	if err := w.close(); err != nil {
		t.Fatal(err)
	}
	i := 0
	if err := eachRecord(p, func(r *Record) error {
		if *r != in[i] {
			t.Errorf("%+v, want %+v", *r, in[i])
		}
		i++
		return nil
	}); err != nil || i != 3 {
		t.Fatal(i, err)
	}
}
