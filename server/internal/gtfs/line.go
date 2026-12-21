package gtfs

import (
	"encoding/binary"
	"math"
)

// Point is a position in millionths of a degree.
type Point struct{ Lon, Lat int32 }

func point(lat, lon float64) Point {
	return Point{int32(math.Round(lon * 1e6)), int32(math.Round(lat * 1e6))}
}

func pack(l []Point) []byte { // differences between points as varints
	var b []byte
	var last Point
	for _, p := range l {
		b = binary.AppendVarint(binary.AppendVarint(b, int64(p.Lon)-int64(last.Lon)), int64(p.Lat)-int64(last.Lat))
		last = p
	}
	return b
}

func unpack(b []byte) []Point {
	var out []Point
	var last Point
	for len(b) > 0 {
		x, n := binary.Varint(b)
		if n <= 0 {
			break
		}
		y, m := binary.Varint(b[n:])
		if m <= 0 {
			break
		}
		b = b[n+m:]
		last = Point{int32(int64(last.Lon) + x), int32(int64(last.Lat) + y)}
		out = append(out, last)
	}
	return out
}
