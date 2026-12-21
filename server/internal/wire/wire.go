// Package wire reads the protocol buffer wire format: just enough for the few formats we
// read, without generated code.
package wire

import (
	"encoding/binary"
	"errors"
	"math"
)

var ErrFormat = errors.New("not a valid protocol buffer")

// Message walks the fields of one message. Lengths are checked, so a damaged one gives an
// error, never a panic.
type Message struct {
	B   []byte
	Num int
	Val uint64 // for numbers, fixed-size ones too
	Sub []byte // for bytes, strings, messages and packed lists
	Err error
}

func (m *Message) varint() uint64 {
	v, n := binary.Uvarint(m.B)
	if n <= 0 {
		m.Err, m.B = ErrFormat, nil
		return 0
	}
	m.B = m.B[n:]
	return v
}

// Next moves to the next field and tells whether there is one.
func (m *Message) Next() bool {
	if len(m.B) == 0 || m.Err != nil {
		return false
	}
	key := m.varint()
	m.Num, m.Val, m.Sub = int(key>>3), 0, nil
	switch key & 7 {
	case 0:
		m.Val = m.varint()
	case 1:
		if len(m.B) < 8 {
			m.Err = ErrFormat
			return false
		}
		m.Val, m.B = binary.LittleEndian.Uint64(m.B), m.B[8:]
	case 2:
		n := m.varint()
		if n > uint64(len(m.B)) {
			m.Err = ErrFormat
			return false
		}
		m.Sub, m.B = m.B[:n], m.B[n:]
	case 5:
		if len(m.B) < 4 {
			m.Err = ErrFormat
			return false
		}
		m.Val, m.B = uint64(binary.LittleEndian.Uint32(m.B)), m.B[4:]
	default:
		m.Err = ErrFormat
	}
	return m.Err == nil
}

// Float is the current field as a 32-bit float.
func (m *Message) Float() float64 { return float64(math.Float32frombits(uint32(m.Val))) }

func Zigzag(v uint64) int64 { return int64(v>>1) ^ -int64(v&1) }

// Packed reads a list of numbers.
type Packed struct{ B []byte }

func (p *Packed) More() bool { return len(p.B) > 0 }

func (p *Packed) Uint() uint64 {
	v, n := binary.Uvarint(p.B)
	if n <= 0 {
		p.B = nil
		return 0
	}
	p.B = p.B[n:]
	return v
}

func (p *Packed) Sint() int64 { return Zigzag(p.Uint()) }
