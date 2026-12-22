// Package csvrows reads CSV files from strangers. encoding/csv alone would read everything
// after a quote that is never closed into memory, as one field.
package csvrows

import (
	"encoding/csv"
	"errors"
	"io"
)

const maxRow = 4 << 20 // bytes

var errLong = errors.New("a row is too long; a quote may not be closed")

// Reader is a csv.Reader that gives up at a row that is too long.
type Reader struct {
	*csv.Reader
	in *limited
}

func New(r io.Reader) *Reader {
	in := &limited{r: r}
	return &Reader{csv.NewReader(in), in}
}

func (r *Reader) Read() ([]string, error) {
	r.in.left = maxRow
	return r.Reader.Read()
}

type limited struct {
	r    io.Reader
	left int
}

func (l *limited) Read(p []byte) (int, error) {
	if l.left <= 0 {
		return 0, errLong
	}
	n, err := l.r.Read(p)
	l.left -= n
	return n, err
}
