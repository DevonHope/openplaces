package store

import (
	"fmt"
	"testing"
	"time"
)

func TestOldSearchesAreForgotten(t *testing.T) {
	st := empty(t)
	if err := st.CacheSearch(ctx, "old", []int64{1}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.db.Exec(`UPDATE live_searches SET at = ?`, time.Now().Add(-keepSearches-time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"new", "newer"} {
		if err := st.CacheSearch(ctx, key, []int64{2}); err != nil {
			t.Fatal(err)
		}
	}
	var n, old int
	if err := st.db.QueryRow(`SELECT count(*), count(*) FILTER (WHERE key='old') FROM live_searches`).Scan(&n, &old); err != nil || n != 2 || old != 0 {
		t.Errorf("%d searches, %d old, %v", n, old, err)
	}
}

func TestSlowReaderHoldsNothingUp(t *testing.T) {
	st := empty(t)
	for i := range 450 {
		upsert(t, st, fmt.Sprintf("pid:%d", i), listed("Cafe", "Cafe", 51.5, -0.12))
	}
	upsert(t, st, "pid:far", listed("Cafe", "Cafe", 10, 10))
	seen := map[int64]bool{}
	err := st.EachInBBox(ctx, everywhere, func(p Place) error {
		if seen[p.ID] = true; len(seen)%200 == 1 { // while the client takes its time
			if _, err := st.db.Exec(`UPDATE places SET name = 'Cafe 2' WHERE id = ?`, p.ID); err != nil {
				return err
			}
			var busy, a, b int
			if err := st.db.QueryRow(`PRAGMA wal_checkpoint(TRUNCATE)`).Scan(&busy, &a, &b); err != nil || busy != 0 {
				t.Errorf("the log can't be cleared: %d %v", busy, err)
			}
		}
		return nil
	})
	if err != nil || len(seen) != 450 {
		t.Errorf("%d places, %v", len(seen), err)
	}
}
