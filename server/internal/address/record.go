package address

import (
	"bufio"
	"compress/gzip"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"os"
)

// Record is one entry of a source, reduced to what is needed here.
type Record struct {
	Number   Number // N is 0 for a street without a number
	Street   string
	Locality string // what people call the town; the municipality when that is all there is
	City     string // the municipality
	Region   string
	Postcode string
	Lat, Lon float64
	Block    bool // the position is that of the block, not of the building

	kind    byte   // address, street, crossing or place
	Street2 string // crossing: the other street
}

const (
	isAddress  = iota
	isStreet   // a point on a street
	isCrossing // where Street and Street2 meet
	isPlace    // Street is the name of a town or neighbourhood, Locality what it is
)

// A source is kept as a compressed list of records, so that building again needs no
// new download. Positions are in 1e-6 degrees.
type recordWriter struct {
	f    *os.File
	z    *gzip.Writer
	w    *bufio.Writer
	last [4]string // locality, city, region and postcode repeat a lot
	n    int
	err  error
}

func newRecordWriter(path string) (*recordWriter, error) {
	f, err := os.Create(path)
	if err != nil {
		return nil, err
	}
	z, _ := gzip.NewWriterLevel(f, gzip.BestSpeed)
	return &recordWriter{f: f, z: z, w: bufio.NewWriterSize(z, 1<<18)}, nil
}

func putString(b []byte, s string) []byte {
	if len(s) > 200 {
		s = s[:200]
	}
	return append(binary.AppendUvarint(b, uint64(len(s))), s...)
}

func (w *recordWriter) put(r *Record) {
	if w.err != nil {
		return
	}
	var room [512]byte
	b := append(room[:0], r.kind)
	head := &b[0]
	for i, s := range []string{r.Locality, r.City, r.Region, r.Postcode} {
		if s != w.last[i] {
			*head |= 8 << i
			b = putString(b, s)
			head = &b[0]
			w.last[i] = s
		}
	}
	if r.Block {
		*head |= 128
	}
	b = putString(b, r.Street)
	if r.kind == isCrossing {
		b = putString(b, r.Street2)
	}
	if r.kind == isAddress {
		b = binary.AppendUvarint(b, uint64(r.Number.N))
		b = putString(b, r.Number.Suffix)
	}
	b = binary.LittleEndian.AppendUint32(b, uint32(int32(math.Round(r.Lat*1e6))))
	b = binary.LittleEndian.AppendUint32(b, uint32(int32(math.Round(r.Lon*1e6))))
	_, w.err = w.w.Write(b)
	w.n++
}

func (w *recordWriter) close() error {
	return errors.Join(w.err, w.w.Flush(), w.z.Close(), w.f.Sync(), w.f.Close())
}

type recordReader struct {
	r    *bufio.Reader
	last [4]string
}

var errRecords = errors.New("a stored address list is damaged; run addresses refresh -force")

func (r *recordReader) str() (string, error) {
	n, err := binary.ReadUvarint(r.r)
	if err != nil || n > 200 {
		return "", errRecords
	}
	b := make([]byte, n)
	if _, err := io.ReadFull(r.r, b); err != nil {
		return "", errRecords
	}
	return string(b), nil
}

// next returns io.EOF after the last record.
func (r *recordReader) next(out *Record) error {
	head, err := r.r.ReadByte()
	if err != nil {
		return err
	}
	*out = Record{kind: head & 7, Block: head&128 != 0}
	for i := range r.last {
		if head&(8<<i) != 0 {
			if r.last[i], err = r.str(); err != nil {
				return err
			}
		}
	}
	out.Locality, out.City, out.Region, out.Postcode = r.last[0], r.last[1], r.last[2], r.last[3]
	if out.Street, err = r.str(); err != nil {
		return err
	}
	if out.kind == isCrossing {
		if out.Street2, err = r.str(); err != nil {
			return err
		}
	}
	if out.kind == isAddress {
		n, err := binary.ReadUvarint(r.r)
		if err != nil {
			return errRecords
		}
		out.Number.N = uint32(n)
		if out.Number.Suffix, err = r.str(); err != nil {
			return err
		}
	}
	var pos [8]byte
	if _, err := io.ReadFull(r.r, pos[:]); err != nil {
		return errRecords
	}
	out.Lat = float64(int32(binary.LittleEndian.Uint32(pos[:4]))) / 1e6
	out.Lon = float64(int32(binary.LittleEndian.Uint32(pos[4:]))) / 1e6
	return nil
}

// eachRecord reads a stored source.
func eachRecord(path string, f func(*Record) error) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	z, err := gzip.NewReader(bufio.NewReaderSize(file, 1<<18))
	if err != nil {
		return errRecords
	}
	return readRecords(bufio.NewReaderSize(z, 1<<18), f)
}

func readRecords(in *bufio.Reader, f func(*Record) error) error {
	r := recordReader{r: in}
	for {
		var rec Record
		switch err := r.next(&rec); err {
		case nil:
		case io.EOF:
			return nil
		default:
			return errors.Join(errRecords, err)
		}
		if err := f(&rec); err != nil {
			return err
		}
	}
}
