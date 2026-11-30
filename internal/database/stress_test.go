package database

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func TestStressRuns(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "heph.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	p, err := db.InsertProject(ctx, "p", "/p", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.LatestStressRun(ctx, p.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
	for i := 1; i <= keepStressRuns+3; i++ {
		_, err := db.InsertStressRun(ctx, StressRun{
			ProjectID: p.ID, URL: "http://localhost/", VUs: i, Status: StressDone,
			Requests: 10, Failed: 1, Series: []StressPoint{{Requests: 10, Failed: 1, AvgMS: 2}},
			StartedAt: time.Now(),
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	r, err := db.LatestStressRun(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if r.VUs != keepStressRuns+3 || len(r.Series) != 1 || r.FailedPercent() != 10 {
		t.Fatalf("unexpected run: %+v", r)
	}
	var n int
	if err := db.sql.QueryRow(`SELECT COUNT(*) FROM stress_runs`).Scan(&n); err != nil || n != keepStressRuns {
		t.Fatalf("kept %d runs, want %d (%v)", n, keepStressRuns, err)
	}
}
