package address

import (
	"archive/zip"
	"bufio"
	"compress/gzip"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"openplaces/internal/csvrows"
)

// Reading official address lists.

// Layout says how a list is written.
type Layout struct {
	Format  string            // csv, openaddresses or nar
	Columns map[string]string // csv: which column holds what; see fields
	Where   map[string]string // only rows with these values
	City    string            // csv: for a list of one municipality
	Region  string
	Box     *[4]float64 // west, south, east, north
}

// Formats lists what Layout.Format can be.
var Formats = []string{"csv", "openaddresses", "nar"}

// fields are the things a column can hold. street can name several columns, joined by +.
var fields = []string{"number", "suffix", "numberto", "suffixto", "street", "locality", "city", "region", "postcode", "lat", "lon", "geometry"}

// ParseColumns reads "number=NO,street=NAME+TYPE".
func ParseColumns(s string) (map[string]string, error) {
	out := map[string]string{}
	for _, p := range strings.Split(s, ",") {
		k, v, ok := strings.Cut(strings.TrimSpace(p), "=")
		if k = strings.ToLower(k); !ok || v == "" || !slices.Contains(fields, k) {
			return nil, fmt.Errorf("columns are written %s=COLUMN, separated by commas", strings.Join(fields, "|"))
		}
		out[k] = v
	}
	if out["number"] == "" || out["street"] == "" || out["geometry"] == "" && (out["lat"] == "" || out["lon"] == "") {
		return nil, errors.New("the columns for number, street, and lat and lon (or geometry) are needed")
	}
	return out, nil
}

// The national address register of Statistics Canada, one row per unit.
var narColumns = map[string]string{"number": "CIVIC_NO", "suffix": "CIVIC_NO_SUFFIX", "street": "OFFICIAL_STREET_NAME+OFFICIAL_STREET_TYPE+OFFICIAL_STREET_DIR",
	"locality": "MAIL_MUN_NAME", "city": "CSD_ENG_NAME", "region": "MAIL_PROV_ABVN", "postcode": "MAIL_POSTAL_CODE", "lat": "BG_LATITUDE", "lon": "BG_LONGITUDE"}

// The CSV files of OpenAddresses.
var openColumns = map[string]string{"number": "NUMBER", "street": "STREET", "locality": "CITY", "region": "REGION", "postcode": "POSTCODE", "lat": "LAT", "lon": "LON"}

const maxUnpacked = 40 << 30

// readList reads path, a plain, gzip or zip file, and gives each address in it to emit. In a
// zip, every .csv, .geojson or .json file counts.
func readList(ctx context.Context, path string, l Layout, emit func(*Record)) (rows int, err error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	head := make([]byte, 4)
	io.ReadFull(f, head)
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return 0, err
	}
	one := func(r io.Reader) error {
		limited := &io.LimitedReader{R: stopping{ctx, r}, N: maxUnpacked}
		b := bufio.NewReaderSize(limited, 1<<20)
		first, _ := b.Peek(64)
		var n int
		var err error
		if t := strings.TrimSpace(strings.TrimPrefix(string(first), "\ufeff")); strings.HasPrefix(t, "{") {
			n, err = readGeoJSON(b, l, emit)
		} else {
			n, err = readCSV(b, l, emit)
		}
		rows += n
		if err == nil && limited.N <= 0 {
			err = errors.New("the list is too large")
		}
		return err
	}
	switch {
	case string(head) == "PK\x03\x04":
		info, err := f.Stat()
		if err != nil {
			return 0, err
		}
		z, err := zip.NewReader(f, info.Size())
		if err != nil {
			return 0, err
		}
		found := false
		for _, e := range z.File {
			name := strings.ToLower(e.Name)
			if !strings.HasSuffix(name, ".csv") && !strings.HasSuffix(name, ".geojson") && !strings.HasSuffix(name, ".json") {
				continue
			}
			// The register comes as one file per province, with the positions in another.
			if l.Format == "nar" && strings.Contains(name, "location") {
				return 0, errors.New("this is the register in parts; use the combined file (see docs/ADDRESSES.md)")
			}
			found = true
			r, err := e.Open()
			if err != nil {
				return rows, err
			}
			err = one(r)
			r.Close()
			if err != nil {
				return rows, fmt.Errorf("%s: %w", e.Name, err)
			}
		}
		if !found {
			return 0, errors.New("no .csv or .geojson in the zip")
		}
		return rows, nil
	case head[0] == 0x1f && head[1] == 0x8b:
		z, err := gzip.NewReader(bufio.NewReaderSize(f, 1<<20))
		if err != nil {
			return 0, err
		}
		return rows, one(z)
	}
	return rows, one(f)
}

// stopping ends reading when its context does.
type stopping struct {
	ctx context.Context
	r   io.Reader
}

func (s stopping) Read(b []byte) (int, error) {
	if err := s.ctx.Err(); err != nil {
		return 0, err
	}
	return s.r.Read(b)
}

func clean(s string) string {
	s = strings.TrimSpace(s)
	if s == "None" || s == "NULL" || s == "null" || s == "<Null>" {
		return ""
	}
	return s
}

func readCSV(in io.Reader, l Layout, emit func(*Record)) (int, error) {
	columns := l.Columns
	switch l.Format {
	case "nar":
		columns = narColumns
	case "openaddresses":
		columns = openColumns
	}
	r := csvrows.New(in)
	r.ReuseRecord, r.LazyQuotes, r.FieldsPerRecord = true, true, -1
	first, err := r.Read()
	if err != nil {
		return 0, fmt.Errorf("the first line: %w", err)
	}
	at := map[string]int{}
	for i, c := range first {
		at[strings.ToLower(strings.TrimSpace(strings.TrimPrefix(c, "\ufeff")))] = i
	}
	var missing []string
	where := func(name string) int {
		i, ok := at[strings.ToLower(name)]
		if !ok {
			missing = append(missing, name)
			return -1
		}
		return i
	}
	get := map[string][]int{}
	for k, v := range columns {
		for _, c := range strings.Split(v, "+") {
			get[k] = append(get[k], where(c))
		}
	}
	type filter struct {
		at   int
		want string
	}
	var only []filter
	for c, v := range l.Where {
		only = append(only, filter{where(c), v})
	}
	blockX, blockY := -1, -1
	if l.Format == "nar" {
		blockX, blockY = where("BF_REPPOINT_X"), where("BF_REPPOINT_Y")
	}
	if missing != nil {
		return 0, fmt.Errorf("the list has no column %s; it has %s", strings.Join(missing, ", "), strings.Join(first, ", "))
	}
	rows := 0
	for {
		row, err := r.Read()
		if err == io.EOF {
			return rows, nil
		}
		if err != nil {
			var bad *csv.ParseError
			if errors.As(err, &bad) {
				continue
			}
			return rows, err
		}
		cell := func(i int) string {
			if i < 0 || i >= len(row) {
				return ""
			}
			return clean(row[i])
		}
		col := func(k string) string {
			is := get[k]
			if len(is) == 1 {
				return cell(is[0])
			}
			var parts []string
			for _, i := range is {
				if v := cell(i); v != "" {
					parts = append(parts, v)
				}
			}
			return strings.Join(parts, " ")
		}
		if slices.ContainsFunc(only, func(f filter) bool { return !strings.EqualFold(cell(f.at), f.want) }) {
			continue
		}
		rows++
		rec := Record{Street: col("street"), Locality: col("locality"), City: col("city"), Region: col("region"), Postcode: col("postcode")}
		if g := col("geometry"); g != "" {
			var ok bool
			if rec.Lat, rec.Lon, ok = geometryPoint(g); !ok {
				continue
			}
		} else {
			lat, err1 := strconv.ParseFloat(col("lat"), 64)
			lon, err2 := strconv.ParseFloat(col("lon"), 64)
			if err1 != nil || err2 != nil || lat == 0 && lon == 0 {
				x, err1 := strconv.ParseFloat(cell(blockX), 64)
				y, err2 := strconv.ParseFloat(cell(blockY), 64)
				if err1 != nil || err2 != nil {
					continue
				}
				lat, lon = fromLambert(x, y)
				rec.Block = true
			}
			rec.Lat, rec.Lon = lat, lon
		}
		number := col("number")
		if s := col("suffix"); s != "" {
			number = strings.TrimSuffix(number, ".0") + " " + s
		}
		give(l, rec, number, emit)
		if to := col("numberto"); to != "" && to != col("number") {
			if s := col("suffixto"); s != "" {
				to += " " + s
			}
			give(l, rec, to, emit)
		}
	}
}

// give completes a record and passes it on, once per house number.
func give(l Layout, rec Record, number string, emit func(*Record)) {
	if rec.City == "" {
		rec.City = l.City
	}
	if rec.Locality == "" {
		rec.Locality = rec.City
	}
	if rec.City == "" {
		rec.City = rec.Locality
	}
	if rec.Region == "" {
		rec.Region = l.Region
	}
	rec.Locality, rec.City, rec.Postcode = tidyCity(rec.Locality), tidyCity(rec.City), tidyPostcode(rec.Postcode)
	if len(rec.Region) <= 3 {
		rec.Region = strings.ToUpper(rec.Region)
	}
	if !l.holds(&rec) {
		return
	}
	for _, n := range parseNumbers(number) {
		r := rec
		r.Number = n
		emit(&r)
	}
}

func (l Layout) holds(r *Record) bool {
	if r.Street == "" || math.Abs(r.Lat) > 90 || math.Abs(r.Lon) > 180 || r.Lat == 0 && r.Lon == 0 || math.IsNaN(r.Lat+r.Lon) {
		return false
	}
	b := l.Box
	return b == nil || r.Lon >= b[0] && r.Lat >= b[1] && r.Lon <= b[2] && r.Lat <= b[3]
}

var numbersIn = regexp.MustCompile(`-?\d+(?:\.\d+)?(?:[eE][-+]?\d+)?`)

// geometryPoint reads the first point of a GeoJSON or WKT geometry, lon before lat.
func geometryPoint(s string) (lat, lon float64, ok bool) {
	if !strings.Contains(strings.ToLower(s), "point") {
		return 0, 0, false
	}
	m := numbersIn.FindAllString(s, 2)
	if len(m) < 2 {
		return 0, 0, false
	}
	lon, err1 := strconv.ParseFloat(m[0], 64)
	lat, err2 := strconv.ParseFloat(m[1], 64)
	return lat, lon, err1 == nil && err2 == nil
}

// readGeoJSON reads the files OpenAddresses makes now: one feature per line.
func readGeoJSON(in *bufio.Reader, l Layout, emit func(*Record)) (int, error) {
	if l.Format != "openaddresses" {
		return 0, errors.New("a GeoJSON list must be one of OpenAddresses (-format openaddresses)")
	}
	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 1<<16), 1<<20)
	rows := 0
	for sc.Scan() {
		if len(sc.Bytes()) == 0 {
			continue
		}
		var f struct {
			Properties struct{ Number, Street, City, District, Region, Postcode string }
			Geometry   struct{ Coordinates []float64 }
		}
		if err := json.Unmarshal(sc.Bytes(), &f); err != nil {
			return rows, fmt.Errorf("line %d: %w", rows+1, err)
		}
		if len(f.Geometry.Coordinates) < 2 {
			continue
		}
		rows++
		p := f.Properties
		give(l, Record{Street: p.Street, Locality: p.City, Region: p.Region, Postcode: p.Postcode, Lat: f.Geometry.Coordinates[1], Lon: f.Geometry.Coordinates[0]}, p.Number, emit)
	}
	return rows, sc.Err()
}

// fromLambert turns Statistics Canada's map coordinates (EPSG:3347, a Lambert conformal
// conic on GRS80) into degrees. Formulas: Snyder, Map Projections, pp. 107-109.
func fromLambert(x, y float64) (lat, lon float64) {
	const rad = math.Pi / 180
	const a, f, x0, y0 = 6378137.0, 1 / 298.257222101, 6200000.0, 3000000.0
	e := math.Sqrt(2*f - f*f)
	t := func(phi float64) float64 {
		s := e * math.Sin(phi)
		return math.Tan(math.Pi/4-phi/2) / math.Pow((1-s)/(1+s), e/2)
	}
	m := func(phi float64) float64 { s := e * math.Sin(phi); return math.Cos(phi) / math.Sqrt(1-s*s) }
	p1, p2, p0 := 49*rad, 77*rad, 63.390675*rad
	n := (math.Log(m(p1)) - math.Log(m(p2))) / (math.Log(t(p1)) - math.Log(t(p2)))
	k := a * m(p1) / (n * math.Pow(t(p1), n))
	rho0 := k * math.Pow(t(p0), n)
	dx, dy := x-x0, rho0-(y-y0)
	rho := math.Hypot(dx, dy)
	ts := math.Pow(rho/k, 1/n)
	phi := math.Pi/2 - 2*math.Atan(ts)
	for range 6 {
		s := e * math.Sin(phi)
		phi = math.Pi/2 - 2*math.Atan(ts*math.Pow((1-s)/(1+s), e/2))
	}
	return phi / rad, math.Atan2(dx, dy)/n/rad - 91.866666666666667
}
