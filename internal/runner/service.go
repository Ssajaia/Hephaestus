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
	ErrNoCommand   = errors.New("no command configured for this project")
	ErrBusy        = errors.New("a run of this kind is already in progress for this project")
	ErrUnknownKind = errors.New("unknown run kind")
)

// maxCommandLength bounds stored command lines.
const maxCommandLength = 1000

// detectors return suggested commands for each run kind.
var detectors = map[string]func(dir string) []Suggestion{
	database.RunKindTest:     Detect,
	database.RunKindLint:     DetectLint,
	database.RunKindSecurity: DetectSecurity,
}

// DetectKind returns suggested commands of a kind for dir.
func DetectKind(kind, dir string) []Suggestion {
	if d, ok := detectors[kind]; ok {
		return d(dir)
	}
	return nil
}

type runKey struct {
	kind      string
	projectID int64
}

// Service stores per-project commands (tests, lint, security), runs them one at a time
// per project and kind, and persists results.
type Service struct {
	db      *database.DB
	timeout time.Duration

	mu      sync.Mutex
	running map[runKey]bool
}

// NewService returns a Service. A zero timeout uses DefaultTimeout.
func NewService(db *database.DB, timeout time.Duration) *Service {
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	return &Service{db: db, timeout: timeout, running: map[runKey]bool{}}
}

// Timeout is the maximum duration of one run.
func (s *Service) Timeout() time.Duration { return s.timeout }

// InputError describes an invalid command.
type InputError struct{ Msg string }

func (e *InputError) Error() string { return e.Msg }

// Command returns the configured command of a kind for a project.
func (s *Service) Command(ctx context.Context, kind string, projectID int64) (string, error) {
	if !database.ValidRunKind(kind) {
		return "", ErrUnknownKind
	}
	return s.db.Command(ctx, projectID, kind)
}

// SetCommand validates and stores a project's command of a kind. An empty
// command clears it, so the detected command is used.
func (s *Service) SetCommand(ctx context.Context, kind string, projectID int64, command string) (string, error) {
	if !database.ValidRunKind(kind) {
		return "", ErrUnknownKind
	}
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
	return command, s.db.SetCommand(ctx, projectID, kind, command)
}

// Run executes the project's command of a kind in dir (or, if none is set,
// the first detected one), waits for it, and stores the result. ctx should
// outlive the HTTP request so results are saved even if the client
// disconnects.
func (s *Service) Run(ctx context.Context, kind string, projectID int64, dir string) (database.CommandRun, error) {
	if !database.ValidRunKind(kind) {
		return database.CommandRun{}, ErrUnknownKind
	}
	command, err := s.db.Command(ctx, projectID, kind)
	if err != nil {
		return database.CommandRun{}, err
	}
	if command == "" {
		if sug := DetectKind(kind, dir); len(sug) > 0 {
			command = sug[0].Command
		}
	}
	args, err := SplitArgs(command)
	if err != nil || len(args) == 0 {
		return database.CommandRun{}, ErrNoCommand
	}

	key := runKey{kind, projectID}
	s.mu.Lock()
	if s.running[key] {
		s.mu.Unlock()
		return database.CommandRun{}, ErrBusy
	}
	s.running[key] = true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.running, key)
		s.mu.Unlock()
	}()

	var before ReportSnapshot
	if kind == database.RunKindTest {
		before = SnapshotReports(dir)
	}
	spec := Spec{Dir: dir, Args: args, Timeout: s.timeout}
	if kind == database.RunKindSecurity {
		spec.MaxOutput = securityMaxOutput
	}
	res, err := Run(ctx, spec)
	if err != nil {
		return database.CommandRun{}, err
	}
	run := database.CommandRun{
		ProjectID: projectID, Kind: kind,
		Command: res.Command, Status: res.Status, ExitCode: res.ExitCode,
		DurationMS: res.Duration.Milliseconds(), Stdout: res.Stdout, Stderr: res.Stderr,
		Truncated: res.Truncated, Error: res.Error, StartedAt: res.StartedAt,
	}
	switch kind {
	case database.RunKindTest:
		run.Summary = ReadReports(dir, before)
	case database.RunKindLint:
		run.Lint = ParseLintOutput(dir, res.Stdout+"\n"+res.Stderr)
	case database.RunKindSecurity:
		run.Security = ParseTrivyJSON(res.Stdout)
		// Keep only the first DefaultMaxOutput bytes of each stream for display.
		if len(run.Stdout) > DefaultMaxOutput {
			run.Stdout, run.Truncated = run.Stdout[:DefaultMaxOutput], true
		}
		if len(run.Stderr) > DefaultMaxOutput {
			run.Stderr, run.Truncated = run.Stderr[:DefaultMaxOutput], true
		}
	}
	return s.db.InsertRun(ctx, run)
}

// Running reports whether a run of a kind is in progress for the project.
func (s *Service) Running(kind string, projectID int64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.running[runKey{kind, projectID}]
}

// Latest returns the most recent run of a kind; found is false if none.
func (s *Service) Latest(ctx context.Context, kind string, projectID int64) (database.CommandRun, bool, error) {
	if !database.ValidRunKind(kind) {
		return database.CommandRun{}, false, ErrUnknownKind
	}
	r, err := s.db.LatestRun(ctx, projectID, kind)
	if errors.Is(err, database.ErrNotFound) {
		return database.CommandRun{}, false, nil
	}
	return r, err == nil, err
}

// Convenience wrappers for test runs.

// TestCommand returns the configured test command.
func (s *Service) TestCommand(ctx context.Context, projectID int64) (string, error) {
	return s.Command(ctx, database.RunKindTest, projectID)
}

// SetTestCommand stores the test command.
func (s *Service) SetTestCommand(ctx context.Context, projectID int64, command string) (string, error) {
	return s.SetCommand(ctx, database.RunKindTest, projectID, command)
}

// RunTests runs the test command.
func (s *Service) RunTests(ctx context.Context, projectID int64, dir string) (database.CommandRun, error) {
	return s.Run(ctx, database.RunKindTest, projectID, dir)
}

// LatestTestRun returns the most recent test run.
func (s *Service) LatestTestRun(ctx context.Context, projectID int64) (database.CommandRun, bool, error) {
	return s.Latest(ctx, database.RunKindTest, projectID)
}
