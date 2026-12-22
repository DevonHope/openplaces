package address

import (
	"encoding/binary"
	"errors"
	"math"
)

// house is one address on a street. Positions are in 1e-5 degrees, about a metre.
type house struct {
	Number
	lat, lon int32
	code     uint32 // postcode, index into the street's list + 1; 0 for none
	source   uint8
	block    bool
}

const (
	unit       = 1e-5
	maxSources = 16
)

func toUnits(deg float64) int32 { return int32(math.Round(deg / unit)) }

func (h *house) at() (lat, lon float64) { return float64(h.lat) * unit, float64(h.lon) * unit }

// suffixCode packs what follows a number: letters, or 1/2.
func suffixCode(s string) uint64 {
	switch {
	case s == "":
		return 0
	case s == "1/2":
		return 27
	case len(s) == 1:
		return uint64(s[0]-'A') + 1
	}
	return 28 + uint64(s[0]-'A')*26 + uint64(s[1]-'A')
}

func suffixText(c uint64) string {
	switch {
	case c == 0:
		return ""
	case c <= 26:
		return string(rune('A' + c - 1))
	case c == 27:
		return "1/2"
	}
	c -= 28
	return string([]byte{byte('A' + c/26%26), byte('A' + c%26)})
}

// packHouses writes a street's houses, sorted by number, in a few bytes each.
func packHouses(codes []string, hs []house) []byte {
	b := binary.AppendUvarint(nil, uint64(len(codes)))
	for _, c := range codes {
		b = append(binary.AppendUvarint(b, uint64(len(c))), c...)
	}
	b = binary.AppendUvarint(b, uint64(len(hs)))
	var last house
	for _, h := range hs {
		b = binary.AppendUvarint(b, uint64(h.N-last.N))
		flags := suffixCode(h.Suffix)<<5 | uint64(h.source)<<1
		if h.block {
			flags |= 1
		}
		b = binary.AppendUvarint(b, flags)
		b = binary.AppendVarint(b, int64(h.lat-last.lat))
		b = binary.AppendVarint(b, int64(h.lon-last.lon))
		b = binary.AppendUvarint(b, uint64(h.code))
		last = h
	}
	return b
}

var errDamaged = errors.New("the address file is damaged; run addresses refresh -force")

func unpackHouses(b []byte) (codes []string, hs []house, err error) {
	u := func() uint64 {
		v, n := binary.Uvarint(b)
		if n <= 0 {
			err, b = errDamaged, nil
			return 0
		}
		b = b[n:]
		return v
	}
	s := func() int64 { v := u(); return int64(v>>1) ^ -int64(v&1) }
	for range u() {
		n := u()
		if err != nil || n > uint64(len(b)) {
			return nil, nil, errDamaged
		}
		codes = append(codes, string(b[:n]))
		b = b[n:]
	}
	n := u()
	if n > uint64(len(b)) {
		return nil, nil, errDamaged
	}
	hs = make([]house, n)
	var last house
	for i := range hs {
		h := &hs[i]
		h.N = last.N + uint32(u())
		flags := u()
		h.Suffix, h.source, h.block = suffixText(flags>>5), uint8(flags>>1&15), flags&1 != 0
		h.lat = last.lat + int32(s())
		h.lon = last.lon + int32(s())
		h.code = uint32(u())
		if h.code > uint32(len(codes)) {
			err = errDamaged
		}
		last = *h
	}
	return codes, hs, err
}

const metersPerDegree = 111195

// meters is accurate enough within a town, and good enough to rank what is farther.
func meters(lat1, lon1, lat2, lon2 float64) float64 {
	return math.Hypot(lat1-lat2, (lon1-lon2)*math.Cos((lat1+lat2)/2*math.Pi/180)) * metersPerDegree
}
