package store

import (
	"path/filepath"
	"testing"
	"time"
)

func TestJobsCountTheirFailures(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t.db")
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	// The table as older versions made it.
	if _, err := st.db.Exec(`DROP TABLE jobs; CREATE TABLE jobs (name TEXT PRIMARY KEY, started INTEGER NOT NULL, finished INTEGER NOT NULL, ok INTEGER NOT NULL, log TEXT NOT NULL);
		INSERT INTO jobs VALUES ('osm', 1, 2, 0, 'x')`); err != nil {
		t.Fatal(err)
	}
	st.Close()
	if st, err = Open(path); err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if r, err := st.JobRun(ctx, "osm"); err != nil || r.Failures != 0 || r.Log != "x" {
		t.Fatalf("upgraded: %+v %v", r, err)
	}
	for i, c := range []struct {
		ok   bool
		want int
	}{{false, 1}, {false, 2}, {true, 0}, {false, 1}} {
		if err := st.SetJobRun(ctx, "osm", JobRun{Started: time.Unix(5, 0), Finished: time.Unix(6, 0), OK: c.ok}); err != nil {
			t.Fatal(err)
		}
		if r, err := st.JobRun(ctx, "osm"); err != nil || r.Failures != c.want || r.OK != c.ok || r.Finished.Unix() != 6 {
			t.Errorf("%d: %+v %v", i, r, err)
		}
	}
	if err := st.SetJobRun(ctx, "new", JobRun{}); err != nil {
		t.Fatal(err)
	}
	if r, _ := st.JobRun(ctx, "new"); r.Failures != 1 {
		t.Errorf("first run: %+v", r)
	}
}
