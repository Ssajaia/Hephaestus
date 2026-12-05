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

func TestCommandsPerKind(t *testing.T) {
	ctx := context.Background()
	db, _ := openTemp(t)
	p, err := db.InsertProject(ctx, "p", "/x/p", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := db.SetCommand(ctx, p.ID, RunKindLint, "golangci-lint run"); err != nil {
		t.Fatal(err)
	}
	if err := db.SetCommand(ctx, p.ID, RunKindTest, "go test ./..."); err != nil {
		t.Fatal(err)
	}
	if c, _ := db.Command(ctx, p.ID, RunKindLint); c != "golangci-lint run" {
		t.Fatalf("lint command = %q", c)
	}
	if c, _ := db.Command(ctx, p.ID, RunKindTest); c != "go test ./..." {
		t.Fatalf("test command = %q", c)
	}
	if _, err := db.Command(ctx, p.ID, "x; DROP TABLE projects"); err == nil {
		t.Fatal("unknown kind accepted")
	}
	if err := db.SetCommand(ctx, p.ID, "nope", "x"); err == nil {
		t.Fatal("unknown kind accepted")
	}

	lint := &LintSummary{Errors: 1, Issues: []LintIssue{{File: "a.go", Line: 2, Column: 3, Severity: SeverityError, Rule: "r", Message: "m"}}}
	if _, err := db.InsertRun(ctx, CommandRun{ProjectID: p.ID, Kind: RunKindLint, Command: "x", Status: "failed", StartedAt: time.Now(), Lint: lint}); err != nil {
		t.Fatal(err)
	}
	got, err := db.LatestRun(ctx, p.ID, RunKindLint)
	if err != nil || got.Lint == nil || got.Lint.Issues[0] != lint.Issues[0] || got.Summary != nil {
		t.Fatalf("lint run = %+v, %v", got, err)
	}
}

func TestImagesPerKind(t *testing.T) {
	ctx := context.Background()
	db, _ := openTemp(t)
	p, err := db.InsertProject(ctx, "p", "/x/p", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := db.SetImage(ctx, p.ID, RunKindSecurity, "aquasec/trivy:latest"); err != nil {
		t.Fatal(err)
	}
	if img, _ := db.Image(ctx, p.ID, RunKindSecurity); img != "aquasec/trivy:latest" {
		t.Fatalf("security image = %q", img)
	}
	if img, _ := db.Image(ctx, p.ID, RunKindTest); img != "" {
		t.Fatalf("test image = %q", img)
	}
	if err := db.SetImage(ctx, p.ID+1, RunKindTest, "x"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown project: %v", err)
	}
	if err := db.SetImage(ctx, p.ID, "bogus", "x"); err == nil {
		t.Fatal("unknown kind accepted")
	}
}
