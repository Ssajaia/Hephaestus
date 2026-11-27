package projects

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/ssajaia/hephaestus/internal/database"
)

func newService(t *testing.T) *Service {
	t.Helper()
	db, err := database.Open(filepath.Join(t.TempDir(), "heph.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return NewService(db)
}

func realDir(t *testing.T, name string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), name)
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	r, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestRegisterAndGet(t *testing.T) {
	ctx := context.Background()
	s := newService(t)
	dir := realDir(t, "alpha")

	p, err := s.Register(ctx, "  "+dir+string(filepath.Separator)+"  ")
	if err != nil {
		t.Fatalf("Register: %v", err)
	}
	if p.Name != "alpha" || p.Path != dir || p.ID == 0 || p.RegisteredAt.IsZero() {
		t.Fatalf("unexpected project %+v", p)
	}
	got, err := s.Get(ctx, p.ID)
	if err != nil || got.Path != dir {
		t.Fatalf("Get = %+v, %v", got, err)
	}
}

func TestRegisterDuplicate(t *testing.T) {
	ctx := context.Background()
	s := newService(t)
	dir := realDir(t, "dup")
	if _, err := s.Register(ctx, dir); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Register(ctx, dir); !errors.Is(err, ErrDuplicate) {
		t.Fatalf("err = %v, want ErrDuplicate", err)
	}
	// Non-canonical spelling of the same directory is also a duplicate.
	if _, err := s.Register(ctx, filepath.Join(dir, "..", filepath.Base(dir))); !errors.Is(err, ErrDuplicate) {
		t.Fatalf("non-canonical err = %v, want ErrDuplicate", err)
	}
}

func TestRegisterDuplicateViaSymlink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges on Windows")
	}
	ctx := context.Background()
	s := newService(t)
	dir := realDir(t, "target")
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Register(ctx, dir); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Register(ctx, link); !errors.Is(err, ErrDuplicate) {
		t.Fatalf("err = %v, want ErrDuplicate", err)
	}
}

func TestRegisterInvalidPaths(t *testing.T) {
	s := newService(t)
	base := t.TempDir()
	file := filepath.Join(base, "file.txt")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	cases := map[string]string{
		"empty":    "",
		"blank":    "   ",
		"relative": "some/relative/dir",
		"missing":  filepath.Join(base, "does-not-exist"),
		"file":     file,
		"nul":      base + "\x00x",
	}
	for name, path := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := s.Register(context.Background(), path)
			var ve *ValidationError
			if !errors.As(err, &ve) {
				t.Fatalf("err = %v, want ValidationError", err)
			}
			if ve.Msg == "" {
				t.Fatal("empty validation message")
			}
		})
	}
}

func TestRegisterUnreadableDirectory(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("permission bits not enforced")
	}
	dir := realDir(t, "locked")
	if err := os.Chmod(dir, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o755) })
	var ve *ValidationError
	if _, err := newService(t).Register(context.Background(), dir); !errors.As(err, &ve) {
		t.Fatalf("err = %v, want ValidationError", err)
	}
}

func TestListOrderedByName(t *testing.T) {
	ctx := context.Background()
	s := newService(t)
	list, err := s.List(ctx)
	if err != nil || len(list) != 0 {
		t.Fatalf("empty list = %v, %v", list, err)
	}
	for _, n := range []string{"charlie", "Alpha", "bravo"} {
		if _, err := s.Register(ctx, realDir(t, n)); err != nil {
			t.Fatal(err)
		}
	}
	list, err = s.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"Alpha", "bravo", "charlie"}
	for i, p := range list {
		if p.Name != want[i] {
			t.Fatalf("order = %v", list)
		}
	}
}

func TestRemoveKeepsDirectory(t *testing.T) {
	ctx := context.Background()
	s := newService(t)
	dir := realDir(t, "keep")
	marker := filepath.Join(dir, "marker.txt")
	if err := os.WriteFile(marker, []byte("keep me"), 0o644); err != nil {
		t.Fatal(err)
	}
	p, err := s.Register(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Remove(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(ctx, p.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Get after remove err = %v", err)
	}
	if b, err := os.ReadFile(marker); err != nil || string(b) != "keep me" {
		t.Fatalf("directory contents changed: %q, %v", b, err)
	}
	if err := s.Remove(ctx, p.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second remove err = %v", err)
	}
	// Re-registration after removal works.
	if _, err := s.Register(ctx, dir); err != nil {
		t.Fatalf("re-register: %v", err)
	}
}
