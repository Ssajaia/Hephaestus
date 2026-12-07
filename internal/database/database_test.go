package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

func openTemp(t *testing.T) (*DB, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "nested", "heph.db")
	db, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	return db, path
}

func TestOpenInitializesSchema(t *testing.T) {
	db, _ := openTemp(t)
	v, err := db.SchemaVersion(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if v != len(migrations) {
		t.Fatalf("schema version = %d, want %d", v, len(migrations))
	}
}

func TestReopenIsIdempotentAndPersists(t *testing.T) {
	ctx := context.Background()
	db, path := openTemp(t)
	if _, err := db.InsertProject(ctx, "a", "/x/a", time.Now()); err != nil {
		t.Fatal(err)
	}
	db.Close()

	db2, err := Open(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer db2.Close()
	list, err := db2.ListProjects(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].Path != "/x/a" {
		t.Fatalf("after reopen got %+v", list)
	}
}

func TestProjectCRUD(t *testing.T) {
	ctx := context.Background()
	db, _ := openTemp(t)
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

	p, err := db.InsertProject(ctx, "b", "/x/b", now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.InsertProject(ctx, "b2", "/x/b", now); !errors.Is(err, ErrDuplicate) {
		t.Fatalf("duplicate insert err = %v, want ErrDuplicate", err)
	}
	got, err := db.GetProject(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "b" || !got.RegisteredAt.Equal(now) {
		t.Fatalf("got %+v", got)
	}
	if err := db.DeleteProject(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.GetProject(ctx, p.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("get after delete err = %v", err)
	}
	if err := db.DeleteProject(ctx, p.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second delete err = %v", err)
	}
}

// TestUpgradeFromOldSchema simulates an existing database created by an
// earlier version of Heph (only the first few migrations applied, as
// v0.1.0 would have left it) and checks that opening it with the current
// build upgrades it in place without losing data.
func TestUpgradeFromOldSchema(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "old.db")

	old, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	const oldVersion = 4 // projects, language_analysis, language_stats, projects.test_command
	for i := 0; i < oldVersion; i++ {
		if _, err := old.ExecContext(ctx, migrations[i]); err != nil {
			t.Fatalf("apply migration %d: %v", i+1, err)
		}
	}
	if _, err := old.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", oldVersion)); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := old.ExecContext(ctx,
		`INSERT INTO projects (name, path, registered_at, test_command) VALUES ('a', '/x/a', ?, 'go test ./...')`, now); err != nil {
		t.Fatal(err)
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}

	db, err := Open(path)
	if err != nil {
		t.Fatalf("Open on old schema: %v", err)
	}
	defer db.Close()

	v, err := db.SchemaVersion(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if v != len(migrations) {
		t.Fatalf("schema version after upgrade = %d, want %d", v, len(migrations))
	}

	list, err := db.ListProjects(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].Path != "/x/a" {
		t.Fatalf("project lost or changed by upgrade: %+v", list)
	}

	// New columns added by later migrations must be usable with their
	// defaults, and the pre-existing test_command must survive untouched.
	p, err := db.GetProject(ctx, list[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if p.Path != "/x/a" {
		t.Fatalf("project after upgrade: %+v", p)
	}
	if cmd, err := db.Command(ctx, list[0].ID, RunKindTest); err != nil || cmd != "go test ./..." {
		t.Fatalf("test_command after upgrade = %q, %v", cmd, err)
	}
	if err := db.SetImage(ctx, list[0].ID, RunKindLint, "golangci/golangci-lint:v1"); err != nil {
		t.Fatalf("writing a column added by a later migration: %v", err)
	}
	if err := db.SaveDockerScan(ctx, DockerScan{Kind: DockerKindImage, Target: "alpine", Status: DockerScanOK, StartedAt: time.Now()}); err != nil {
		t.Fatalf("writing to a table added by a later migration: %v", err)
	}
}

// TestOpenRejectsNewerSchema guards against silently truncating or
// corrupting a database written by a future version of Heph.
func TestOpenRejectsNewerSchema(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "future.db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.sql.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", len(migrations)+1)); err != nil {
		t.Fatal(err)
	}
	db.Close()

	if _, err := Open(path); err == nil {
		t.Fatal("expected an error opening a database from a newer version")
	}
}
