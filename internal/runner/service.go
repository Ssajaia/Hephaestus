package runner

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/ssajaia/hephaestus/internal/database"
)

// Service errors. Messages are safe to show users.
var (
	ErrNoCommand = errors.New("no test command configured for this project")
	ErrBusy      = errors.New("a test run is already in progress for this project")
)

// maxCommandLength bounds stored command lines.
const maxCommandLength = 1000

// Service stores per-project test commands, runs them one at a time per
// project, and persists results.
type Service struct {
	db      *database.DB
	timeout time.Duration

	mu      sync.Mutex
	running map[int64]bool
}

// NewService returns a Service. A zero timeout uses DefaultTimeout.
func NewService(db *database.DB, timeout time.Duration) *Service {
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	return &Service{db: db, timeout: timeout, running: map[int64]bool{}}
}

// Timeout is the maximum duration of one run.
func (s *Service) Timeout() time.Duration { return s.timeout }

// TestCommand returns the configured command for a project.
func (s *Service) TestCommand(ctx context.Context, projectID int64) (string, error) {
	return s.db.TestCommand(ctx, projectID)
}

// SetTestCommand validates and stores a project's test command. An empty
// command clears it.
func (s *Service) SetTestCommand(ctx context.Context, projectID int64, command string) (string, error) {
	command = strings.TrimSpace(command)
	if len(command) > maxCommandLength {
		return "", &InputError{Msg: "The command is too long."}
	}
	if strings.ContainsRune(command, 0) {
		return "", &InputError{Msg: "The command contains invalid characters."}
	}
	if _, err := SplitArgs(command); err != nil {
		return "", &InputError{Msg: "Invalid command: " + err.Error() + "."}
	}
	return command, s.db.SetTestCommand(ctx, projectID, command)
}

// InputError describes an invalid command.
type InputError struct{ Msg string }

func (e *InputError) Error() string { return e.Msg }

// RunTests runs the project's test command in dir (or, if none is set, the
// first detected one), waits for it, and stores
// the result. ctx should outlive the HTTP request so results are saved even
// if the client disconnects.
func (s *Service) RunTests(ctx context.Context, projectID int64, dir string) (database.CommandRun, error) {
	command, err := s.db.TestCommand(ctx, projectID)
	if err != nil {
		return database.CommandRun{}, err
	}
	if command == "" {
		if sug := Detect(dir); len(sug) > 0 {
			command = sug[0].Command
		}
	}
	args, err := SplitArgs(command)
	if err != nil || len(args) == 0 {
		return database.CommandRun{}, ErrNoCommand
	}

	s.mu.Lock()
	if s.running[projectID] {
		s.mu.Unlock()
		return database.CommandRun{}, ErrBusy
	}
	s.running[projectID] = true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.running, projectID)
		s.mu.Unlock()
	}()

	before := SnapshotReports(dir)
	res, err := Run(ctx, Spec{Dir: dir, Args: args, Timeout: s.timeout})
	if err != nil {
		return database.CommandRun{}, err
	}
	return s.db.InsertRun(ctx, database.CommandRun{
		ProjectID: projectID, Kind: database.RunKindTest,
		Command: res.Command, Status: res.Status, ExitCode: res.ExitCode,
		DurationMS: res.Duration.Milliseconds(), Stdout: res.Stdout, Stderr: res.Stderr,
		Truncated: res.Truncated, Error: res.Error, StartedAt: res.StartedAt,
		Summary: ReadReports(dir, before),
	})
}

// Running reports whether a test run is in progress for the project.
func (s *Service) Running(projectID int64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.running[projectID]
}

// LatestTestRun returns the most recent test run; found is false if none.
func (s *Service) LatestTestRun(ctx context.Context, projectID int64) (database.CommandRun, bool, error) {
	r, err := s.db.LatestRun(ctx, projectID, database.RunKindTest)
	if errors.Is(err, database.ErrNotFound) {
		return database.CommandRun{}, false, nil
	}
	return r, err == nil, err
}
