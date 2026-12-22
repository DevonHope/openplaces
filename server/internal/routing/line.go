package routing

import (
	"errors"
	"math"
)

// Point is longitude, latitude.
type Point [2]float64

// DecodeLine reads Google's polyline format with 6 decimals, as Valhalla writes it.
func DecodeLine(s string) ([]Point, error) {
	out := make([]Point, 0, len(s)/4)
	var lat, lon int64
	for i := 0; i < len(s); {
		for _, v := range []*int64{&lat, &lon} {
			var n int64
			for shift := 0; ; shift += 5 {
				if i >= len(s) || shift > 40 {
					return nil, errors.New("broken line")
				}
				c := int64(s[i]) - 63
				i++
				n |= (c & 31) << shift
				if c < 32 {
					break
				}
			}
			if n&1 == 1 {
				*v += ^(n >> 1)
			} else {
				*v += n >> 1
			}
		}
		out = append(out, Point{float64(lon) / 1e6, float64(lat) / 1e6})
	}
	return out, nil
}

// EncodeLine writes that format.
func EncodeLine(l []Point) string {
	var b []byte
	var lat, lon int64
	put := func(v int64) {
		v <<= 1
		if v < 0 {
			v = ^v
		}
		for ; v >= 32; v >>= 5 {
			b = append(b, byte(v&31|32)+63)
		}
		b = append(b, byte(v)+63)
	}
	for _, p := range l {
		y, x := int64(math.Round(p[1]*1e6)), int64(math.Round(p[0]*1e6))
		put(y - lat)
		put(x - lon)
		lat, lon = y, x
	}
	return string(b)
}

const metresPerDegree = 111195

// Metres is the distance between two points close to each other.
func Metres(a, b Point) float64 {
	return math.Hypot((a[0]-b[0])*metresPerDegree*math.Cos((a[1]+b[1])/2*math.Pi/180), (a[1]-b[1])*metresPerDegree)
}

// Length of a line in metres.
func Length(l []Point) (sum float64) {
	for i := 1; i < len(l); i++ {
		sum += Metres(l[i-1], l[i])
	}
	return
}

// bearing in degrees clockwise from north.
func bearing(a, b Point) float64 {
	return math.Mod(math.Atan2((b[0]-a[0])*math.Cos(a[1]*math.Pi/180), b[1]-a[1])*180/math.Pi+360, 360)
}

// along returns the point at a distance from the start of a line, and the direction there.
func along(l []Point, d float64) (Point, float64) {
	for i := 1; i < len(l); i++ {
		m := Metres(l[i-1], l[i])
		if m > 0 && (d <= m || i == len(l)-1) {
			f := min(d/m, 1)
			return Point{l[i-1][0] + f*(l[i][0]-l[i-1][0]), l[i-1][1] + f*(l[i][1]-l[i-1][1])}, bearing(l[i-1], l[i])
		}
		d -= m
	}
	return l[len(l)-1], 0
}
