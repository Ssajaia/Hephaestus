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
	s.running[p.ID] = true // simulate a run in progress
	if _, err := s.RunTests(ctx, p.ID, p.Path); !errors.Is(err, ErrBusy) {
		t.Fatalf("err = %v, want ErrBusy", err)
	}
	delete(s.running, p.ID)
	if _, err := s.RunTests(ctx, p.ID, p.Path); err != nil {
		t.Fatal(err)
	}
	if s.Running(p.ID) {
		t.Fatal("still marked running")
	}
}
