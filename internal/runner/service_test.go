package runner

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ssajaia/hephaestus/internal/database"
)

func newService(t *testing.T) (*Service, *database.DB, database.Project) {
	t.Helper()
	db, err := database.Open(filepath.Join(t.TempDir(), "heph.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	dir := t.TempDir()
	p, err := db.InsertProject(context.Background(), "p", dir, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return NewService(db, 30*time.Second), db, p
}

func TestServiceCommandValidation(t *testing.T) {
	s, _, p := newService(t)
	ctx := context.Background()
	var ie *InputError
	for _, bad := range []string{`go test "x`, strings.Repeat("a", 1001), "go\x00test"} {
		if _, err := s.SetTestCommand(ctx, p.ID, bad); !errors.As(err, &ie) {
			t.Errorf("SetTestCommand(%q) err = %v, want InputError", bad, err)
		}
	}
	if got, err := s.SetTestCommand(ctx, p.ID, "  go test ./...  "); err != nil || got != "go test ./..." {
		t.Fatalf("got %q, %v", got, err)
	}
	if got, _ := s.TestCommand(ctx, p.ID); got != "go test ./..." {
		t.Fatalf("stored %q", got)
	}
	if _, err := s.SetTestCommand(ctx, 999, "x"); !errors.Is(err, database.ErrNotFound) {
		t.Fatalf("missing project err = %v", err)
	}
}

func TestServiceRunPersistsResult(t *testing.T) {
	s, db, p := newService(t)
	ctx := context.Background()
	if _, err := s.RunTests(ctx, p.ID, p.Path); !errors.Is(err, ErrNoCommand) {
		t.Fatalf("no command err = %v", err)
	}

	cmd := JoinArgs(helper(t, "fail"))
	if _, err := s.SetTestCommand(ctx, p.ID, cmd); err != nil {
		t.Fatal(err)
	}
	run, err := s.RunTests(ctx, p.ID, p.Path)
	if err != nil {
		t.Fatal(err)
	}
	if run.ID == 0 || run.Status != StatusFailed || run.ExitCode != 3 || !strings.Contains(run.Stderr, "assertion failed") {
		t.Fatalf("run = %+v", run)
	}
	latest, found, err := s.LatestTestRun(ctx, p.ID)
	if err != nil || !found || latest.ID != run.ID || latest.Stdout != run.Stdout {
		t.Fatalf("latest = %+v, %v, %v", latest, found, err)
	}

	// Removing the project removes its runs.
	if err := db.DeleteProject(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	if _, found, _ := s.LatestTestRun(ctx, p.ID); found {
		t.Fatal("runs not removed with project")
	}
}

func TestServiceRejectsConcurrentRun(t *testing.T) {
	s, _, p := newService(t)
	ctx := context.Background()
	if _, err := s.SetTestCommand(ctx, p.ID, JoinArgs(helper(t, "pass"))); err != nil {
		t.Fatal(err)
	}
	s.running[runKey{database.RunKindTest, p.ID}] = &activeRun{cancel: func() {}} // simulate a run in progress
	if _, err := s.RunTests(ctx, p.ID, p.Path); !errors.Is(err, ErrBusy) {
		t.Fatalf("err = %v, want ErrBusy", err)
	}
	delete(s.running, runKey{database.RunKindTest, p.ID})
	if _, err := s.RunTests(ctx, p.ID, p.Path); err != nil {
		t.Fatal(err)
	}
	if s.Running(database.RunKindTest, p.ID) {
		t.Fatal("still marked running")
	}
}

func TestServiceUsesDetectedCommandAndReadsReports(t *testing.T) {
	s, _, p := newService(t)
	ctx := context.Background()

	// No command set and nothing detectable.
	if _, err := s.RunTests(ctx, p.ID, p.Path); !errors.Is(err, ErrNoCommand) {
		t.Fatalf("err = %v", err)
	}

	// Explicit command that writes a JUnit report.
	if _, err := s.SetTestCommand(ctx, p.ID, JoinArgs(helper(t, "junit"))); err != nil {
		t.Fatal(err)
	}
	run, err := s.RunTests(ctx, p.ID, p.Path)
	if err != nil {
		t.Fatal(err)
	}
	if run.Summary == nil || run.Summary.Total != 2 || run.Summary.Failed != 1 || run.Summary.Failures[0].Message != "nope" {
		t.Fatalf("summary = %+v", run.Summary)
	}
	latest, _, _ := s.LatestTestRun(ctx, p.ID)
	if latest.Summary == nil || latest.Summary.Passed != 1 {
		t.Fatalf("summary not persisted: %+v", latest.Summary)
	}

	// Cleared command falls back to the detected build tool.
	if _, err := s.SetTestCommand(ctx, p.ID, ""); err != nil {
		t.Fatal(err)
	}
	touch(t, p.Path, "go.mod", "module x\n\ngo 1.24\n")
	run, err = s.RunTests(ctx, p.ID, p.Path)
	if err != nil {
		t.Fatal(err)
	}
	if run.Command != "go test -v ./..." {
		t.Fatalf("command = %q, want detected go test", run.Command)
	}
	if run.Summary != nil {
		t.Fatalf("stale report reused: %+v", run.Summary)
	}
}

func TestServiceLintRun(t *testing.T) {
	s, _, p := newService(t)
	ctx := context.Background()
	touch(t, p.Path, "main.go", "package main")

	if _, err := s.SetCommand(ctx, "bogus", p.ID, "x"); !errors.Is(err, ErrUnknownKind) {
		t.Fatalf("unknown kind err = %v", err)
	}
	if _, err := s.SetCommand(ctx, database.RunKindLint, p.ID, JoinArgs(helper(t, "lint"))); err != nil {
		t.Fatal(err)
	}
	// Lint and test commands are stored separately.
	if cmd, _ := s.TestCommand(ctx, p.ID); cmd != "" {
		t.Fatalf("test command changed: %q", cmd)
	}

	run, err := s.Run(ctx, database.RunKindLint, p.ID, p.Path)
	if err != nil {
		t.Fatal(err)
	}
	if run.Kind != database.RunKindLint || run.Status != StatusFailed || run.Summary != nil {
		t.Fatalf("run = %+v", run)
	}
	if run.Lint == nil || len(run.Lint.Issues) != 1 || run.Lint.Issues[0].File != "main.go" || run.Lint.Issues[0].Line != 3 {
		t.Fatalf("lint = %+v", run.Lint)
	}
	latest, found, err := s.Latest(ctx, database.RunKindLint, p.ID)
	if err != nil || !found || latest.Lint == nil || latest.Lint.Issues[0].Message != "unreachable code" {
		t.Fatalf("latest = %+v, %v, %v", latest, found, err)
	}
	if _, found, _ := s.Latest(ctx, database.RunKindTest, p.ID); found {
		t.Fatal("lint run listed as test run")
	}

	// With no stored command, the detected linter is used.
	if _, err := s.SetCommand(ctx, database.RunKindLint, p.ID, ""); err != nil {
		t.Fatal(err)
	}
	touch(t, p.Path, "go.mod", "module x\n\ngo 1.24\n")
	run, err = s.Run(ctx, database.RunKindLint, p.ID, p.Path)
	if err != nil {
		t.Fatal(err)
	}
	if run.Command != "golangci-lint run" {
		t.Fatalf("command = %q, want detected golangci-lint", run.Command)
	}
}

func waitNotRunning(t *testing.T, s *Service, kind string, id int64) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for s.Running(kind, id) {
		if time.Now().After(deadline) {
			t.Fatal("run did not finish")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestServiceStartRunsInBackground(t *testing.T) {
	s, _, p := newService(t)
	ctx := context.Background()
	if _, err := s.SetTestCommand(ctx, p.ID, JoinArgs(helper(t, "pass"))); err != nil {
		t.Fatal(err)
	}
	if err := s.Start(database.RunKindTest, p.ID, p.Path); err != nil {
		t.Fatal(err)
	}
	waitNotRunning(t, s, database.RunKindTest, p.ID)
	run, found, err := s.Latest(ctx, database.RunKindTest, p.ID)
	if err != nil || !found || run.Status != StatusPassed {
		t.Fatalf("latest = %+v %v %v", run, found, err)
	}
	if err := s.Start("bogus", p.ID, p.Path); !errors.Is(err, ErrUnknownKind) {
		t.Fatalf("unknown kind: %v", err)
	}
	if err := s.Start(database.RunKindLint, p.ID, p.Path); !errors.Is(err, ErrNoCommand) {
		t.Fatalf("no command: %v", err)
	}
}

func TestServiceStop(t *testing.T) {
	s, _, p := newService(t)
	ctx := context.Background()
	if _, err := s.SetTestCommand(ctx, p.ID, JoinArgs(helper(t, "sleep"))); err != nil {
		t.Fatal(err)
	}
	if s.Stop(database.RunKindTest, p.ID) {
		t.Fatal("Stop with nothing running returned true")
	}
	if st := s.Status(database.RunKindTest, p.ID); st.Running {
		t.Fatalf("status = %+v", st)
	}
	if err := s.Start(database.RunKindTest, p.ID, p.Path); err != nil {
		t.Fatal(err)
	}
	if err := s.Start(database.RunKindTest, p.ID, p.Path); !errors.Is(err, ErrBusy) {
		t.Fatalf("second start: %v", err)
	}
	if s.Running(database.RunKindLint, p.ID) {
		t.Fatal("other kind reported as running")
	}
	time.Sleep(200 * time.Millisecond)
	st := s.Status(database.RunKindTest, p.ID)
	if !st.Running || st.Command == "" || st.StartedAt.IsZero() {
		t.Fatalf("status = %+v", st)
	}
	begin := time.Now()
	if !s.Stop(database.RunKindTest, p.ID) {
		t.Fatal("Stop returned false")
	}
	waitNotRunning(t, s, database.RunKindTest, p.ID)
	if time.Since(begin) > 10*time.Second {
		t.Fatal("stop did not interrupt the command")
	}
	run, found, err := s.Latest(ctx, database.RunKindTest, p.ID)
	if err != nil || !found || run.Status != StatusStopped || run.ID == 0 {
		t.Fatalf("stopped run = %+v %v %v", run, found, err)
	}
}

func TestServiceCloseStopsRuns(t *testing.T) {
	s, db, p := newService(t)
	ctx := context.Background()
	if _, err := s.SetTestCommand(ctx, p.ID, JoinArgs(helper(t, "sleep"))); err != nil {
		t.Fatal(err)
	}
	if err := s.Start(database.RunKindTest, p.ID, p.Path); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	s.Close()
	run, err := db.LatestRun(ctx, p.ID, database.RunKindTest)
	if err != nil || run.Status != StatusStopped {
		t.Fatalf("run after Close = %+v %v", run, err)
	}
}

func TestServiceHistory(t *testing.T) {
	s, _, p := newService(t)
	ctx := context.Background()
	if _, err := s.SetTestCommand(ctx, p.ID, JoinArgs(helper(t, "pass"))); err != nil {
		t.Fatal(err)
	}
	var ids []int64
	for i := 0; i < 3; i++ {
		run, err := s.Run(ctx, database.RunKindTest, p.ID, p.Path)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, run.ID)
	}
	hist, err := s.History(ctx, database.RunKindTest, p.ID)
	if err != nil || len(hist) != 3 || hist[0].ID != ids[2] || hist[2].ID != ids[0] {
		t.Fatalf("history = %+v, %v", hist, err)
	}
	if h, _ := s.History(ctx, database.RunKindLint, p.ID); len(h) != 0 {
		t.Fatalf("lint history = %+v", h)
	}
	run, found, err := s.Get(ctx, database.RunKindTest, p.ID, ids[1])
	if err != nil || !found || run.ID != ids[1] {
		t.Fatalf("get = %+v %v %v", run, found, err)
	}
	if _, found, _ := s.Get(ctx, database.RunKindLint, p.ID, ids[1]); found {
		t.Fatal("run found under the wrong kind")
	}
	if _, found, _ := s.Get(ctx, database.RunKindTest, p.ID+1, ids[1]); found {
		t.Fatal("run found under the wrong project")
	}
}
