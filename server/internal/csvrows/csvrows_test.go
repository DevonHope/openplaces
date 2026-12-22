package csvrows

import (
	"errors"
	"io"
	"strings"
	"testing"
)

func TestUnclosedQuote(t *testing.T) {
	good := strings.Repeat("a,b\n", 2*maxRow/4) // more than a row may have, in many rows
	r := New(io.MultiReader(strings.NewReader(good+"a,\"b\n"), strings.NewReader(good)))
	r.LazyQuotes = true
	n := 0
	for {
		_, err := r.Read()
		if err != nil {
			if !errors.Is(err, errLong) {
				t.Error(err)
			}
			break
		}
		n++
	}
	if n != 2*maxRow/4 {
		t.Errorf("%d rows", n)
	}
}
