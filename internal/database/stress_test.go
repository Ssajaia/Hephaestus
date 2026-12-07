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

func TestListAndGetStressRuns(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "heph.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	p, _ := db.InsertProject(ctx, "p", "/p", time.Now())
	q, _ := db.InsertProject(ctx, "q", "/q", time.Now())
	var ids []int64
	for i := 1; i <= 3; i++ {
		r, err := db.InsertStressRun(ctx, StressRun{ProjectID: p.ID, URL: "http://localhost/", VUs: i, Status: StressDone,
			Series: []StressPoint{{Requests: 5}}, StartedAt: time.Now()})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, r.ID)
	}
	list, err := db.ListStressRuns(ctx, p.ID)
	if err != nil || len(list) != 3 || list[0].ID != ids[2] || list[0].VUs != 3 || list[0].Series != nil {
		t.Fatalf("list = %+v, %v", list, err)
	}
	if l, _ := db.ListStressRuns(ctx, q.ID); len(l) != 0 {
		t.Fatalf("other project's list = %+v", l)
	}
	r, err := db.GetStressRun(ctx, p.ID, ids[0])
	if err != nil || r.VUs != 1 || len(r.Series) != 1 {
		t.Fatalf("get = %+v, %v", r, err)
	}
	if _, err := db.GetStressRun(ctx, q.ID, ids[0]); !errors.Is(err, ErrNotFound) {
		t.Fatalf("other project: %v", err)
	}
}
