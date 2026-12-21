package live

import (
	"fmt"
	"testing"
	"time"

	"openplaces/internal/store"
)

func TestNewsGoesToTheRightPage(t *testing.T) {
	v := New(func(a, b int) int { return a + b })
	mine, stop := v.Subscribe("alice", "one")
	other, stopOther := v.Subscribe("alice", "two")
	defer stopOther()
	a, err := v.Set("alice", "one", store.BBox{MaxLon: 1, MaxLat: 1}, []string{"x"})
	if err != nil || len(v.Open()) != 1 {
		t.Fatal(v.Open(), err)
	}
	v.Notify(a, 1, true)
	v.Notify(a, 2, false) // joins the first
	select {
	case n := <-mine:
		if n != 3 {
			t.Errorf("news: %d", n)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no news")
	}
	select {
	case <-other:
		t.Error("news for another page")
	default:
	}
	stop()
	if len(v.Open()) != 1 {
		t.Error("a page that reconnects would lose its view at once")
	}
	v.open[a.key].until = time.Now().Add(-time.Second)
	if len(v.Open()) != 0 {
		t.Error("the view of a closed page stays")
	}
}

func TestOneUserCantTakeAllViews(t *testing.T) {
	v := New(func(a, b int) int { return b })
	var err error
	for i := range maxPerUser + 1 {
		_, err = v.Set("alice", fmt.Sprint("page", i), store.BBox{}, nil)
	}
	if err != ErrBusy {
		t.Errorf("%d maps open: %v", maxPerUser+1, err)
	}
	if _, err := v.Set("bob", "page", store.BBox{}, nil); err != nil {
		t.Error(err)
	}
}
