package database

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestRunsStorageAndPruning(t *testing.T) {
	ctx := context.Background()
	db, path := openTemp(t)
	p, err := db.InsertProject(ctx, "p", "/x/p", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.LatestRun(ctx, p.ID, RunKindTest); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v", err)
	}
	var last CommandRun
	for i := 0; i < keepRunsPerKind+5; i++ {
		last, err = db.InsertRun(ctx, CommandRun{
			ProjectID: p.ID, Kind: RunKindTest, Command: "go test ./...", Status: "failed",
			ExitCode: 1, DurationMS: int64(i), Stdout: "out", Stderr: "err", Truncated: true, StartedAt: time.Now(),
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	got, err := db.LatestRun(ctx, p.ID, RunKindTest)
	if err != nil || got.ID != last.ID || got.DurationMS != keepRunsPerKind+4 || !got.Truncated || got.Stderr != "err" {
		t.Fatalf("latest = %+v, %v", got, err)
	}
	var n int
	db.sql.QueryRow("SELECT COUNT(*) FROM command_runs").Scan(&n)
	if n != keepRunsPerKind {
		t.Fatalf("kept %d runs, want %d", n, keepRunsPerKind)
	}

	if err := db.SetTestCommand(ctx, p.ID, "npm test"); err != nil {
		t.Fatal(err)
	}
	db.Close()
	db2, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db2.Close()
	if cmd, _ := db2.TestCommand(ctx, p.ID); cmd != "npm test" {
		t.Fatalf("command after reopen = %q", cmd)
	}
	if _, err := db2.LatestRun(ctx, p.ID, RunKindTest); err != nil {
		t.Fatalf("run lost after reopen: %v", err)
	}
}
