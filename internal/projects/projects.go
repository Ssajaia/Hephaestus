// Package projects implements project registration and path validation.
package projects

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/ssajaia/hephaestus/internal/database"
)

// Project is re-exported for callers that don't need the database package.
type Project = database.Project

// Sentinel errors returned by the service.
var (
	ErrNotFound  = errors.New("project not found")
	ErrDuplicate = errors.New("this directory is already registered")
)

// ValidationError describes invalid user input. Its message is safe to show users.
type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

func invalid(format string, a ...any) error {
	return &ValidationError{Msg: fmt.Sprintf(format, a...)}
}

// Service coordinates validation and persistence.
type Service struct {
	db  *database.DB
	now func() time.Time
}

// NewService returns a Service backed by db.
func NewService(db *database.DB) *Service {
	return &Service{db: db, now: time.Now}
}

// ValidatePath checks that raw is an absolute path to an existing, readable
// directory and returns its canonical form (cleaned, symlinks resolved).
// It only reads metadata and the directory listing; it never writes.
func ValidatePath(raw string) (string, error) {
	p := strings.TrimSpace(raw)
	if p == "" {
		return "", invalid("A directory path is required.")
	}
	if strings.ContainsRune(p, 0) {
		return "", invalid("The path contains invalid characters.")
	}
	if !filepath.IsAbs(p) {
		return "", invalid("The path %q is not absolute. Provide a full path such as /home/me/project.", p)
	}
	p = filepath.Clean(p)

	resolved, err := filepath.EvalSymlinks(p)
	if err != nil {
		switch {
		case errors.Is(err, os.ErrNotExist):
			return "", invalid("The directory %q does not exist.", p)
		case errors.Is(err, os.ErrPermission):
			return "", invalid("Permission denied while accessing %q.", p)
		default:
			return "", invalid("Cannot access %q: %v", p, err)
		}
	}

	info, err := os.Stat(resolved)
	if err != nil {
		if errors.Is(err, os.ErrPermission) {
			return "", invalid("Permission denied while accessing %q.", p)
		}
		return "", invalid("Cannot access %q: %v", p, err)
	}
	if !info.IsDir() {
		return "", invalid("%q is not a directory.", p)
	}

	// Confirm the directory is readable by listing a single entry.
	f, err := os.Open(resolved)
	if err != nil {
		if errors.Is(err, os.ErrPermission) {
			return "", invalid("The directory %q is not readable (permission denied).", p)
		}
		return "", invalid("Cannot open %q: %v", p, err)
	}
	defer f.Close()
	if _, err := f.Readdirnames(1); err != nil && !errors.Is(err, io.EOF) {
		return "", invalid("The directory %q is not readable: %v", p, err)
	}
	return resolved, nil
}

// Register validates path and stores a new project named after its basename.
func (s *Service) Register(ctx context.Context, path string) (Project, error) {
	canonical, err := ValidatePath(path)
	if err != nil {
		return Project{}, err
	}
	name := filepath.Base(canonical)
	if name == string(filepath.Separator) || name == "." || name == "" {
		name = canonical
	}
	p, err := s.db.InsertProject(ctx, name, canonical, s.now())
	if errors.Is(err, database.ErrDuplicate) {
		return Project{}, ErrDuplicate
	}
	return p, err
}

// List returns all registered projects.
func (s *Service) List(ctx context.Context) ([]Project, error) {
	return s.db.ListProjects(ctx)
}

// Get returns one project by ID.
func (s *Service) Get(ctx context.Context, id int64) (Project, error) {
	p, err := s.db.GetProject(ctx, id)
	if errors.Is(err, database.ErrNotFound) {
		return Project{}, ErrNotFound
	}
	return p, err
}

// Remove deletes the registration only. The project directory is never touched.
func (s *Service) Remove(ctx context.Context, id int64) error {
	err := s.db.DeleteProject(ctx, id)
	if errors.Is(err, database.ErrNotFound) {
		return ErrNotFound
	}
	return err
}
