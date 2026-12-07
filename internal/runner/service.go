package runner

import (
	"context"
	"errors"
	"log/slog"
	"os/exec"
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

// dockerImages maps a suggested tool to an image that contains it. Tools that
// need the project's own dependencies installed (npm, pytest, PHPStan, ...)
// have no image, because a bare image cannot run them.
var dockerImages = map[string]string{
	"Go": "golang:1", "go vet": "golang:1", "golangci-lint": "golangci/golangci-lint:latest",
	"Cargo": "rust:1",
	"Maven": "maven:3-eclipse-temurin-21", "Maven (wrapper)": "maven:3-eclipse-temurin-21",
	"Checkstyle": "maven:3-eclipse-temurin-21", "PMD": "maven:3-eclipse-temurin-21",
	"Gradle": "gradle:jdk21", "Gradle (wrapper)": "gradle:jdk21", "Gradle check": "gradle:jdk21",
	".NET": "mcr.microsoft.com/dotnet/sdk:9.0", "dotnet format": "mcr.microsoft.com/dotnet/sdk:9.0",
	"dotnet": "mcr.microsoft.com/dotnet/sdk:9.0",
	"Ruff":   "ghcr.io/astral-sh/ruff:latest", "ShellCheck": "koalaman/shellcheck:stable",
	"trivy": "aquasec/trivy:latest",
}

// DetectKind returns suggested commands of a kind for dir.
func DetectKind(kind, dir string) []Suggestion {
	d, ok := detectors[kind]
	if !ok {
		return nil
	}
	sug := d(dir)
	for i := range sug {
		sug[i].Image = dockerImages[sug[i].Tool]
	}
	return sug
}

type runKey struct {
	kind      string
	projectID int64
}

// activeRun is a run in progress.
type activeRun struct {
	cancel    context.CancelFunc
	startedAt time.Time
	command   string
}

// RunStatus describes the run of a kind that is in progress for a project.
type RunStatus struct {
	Running   bool      `json:"running"`
	StartedAt time.Time `json:"startedAt,omitempty"`
	Command   string    `json:"command,omitempty"`
}

// Service stores per-project commands (tests, lint, security), runs them one at a time
// per project and kind, and persists results.
type Service struct {
	db      *database.DB
	timeout time.Duration

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	mu      sync.Mutex
	running map[runKey]*activeRun
}

// NewService returns a Service. A zero timeout uses DefaultTimeout. Call
// Close to stop runs started with Start.
func NewService(db *database.DB, timeout time.Duration) *Service {
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &Service{db: db, timeout: timeout, ctx: ctx, cancel: cancel, running: map[runKey]*activeRun{}}
}

// Close stops running commands and waits until their results are saved.
func (s *Service) Close() {
	s.cancel()
	s.wg.Wait()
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

// Image returns the Docker image configured for a kind ("" runs on the host).
func (s *Service) Image(ctx context.Context, kind string, projectID int64) (string, error) {
	if !database.ValidRunKind(kind) {
		return "", ErrUnknownKind
	}
	return s.db.Image(ctx, projectID, kind)
}

// SetImage validates and stores the Docker image of a kind. An empty image
// runs commands on the host.
func (s *Service) SetImage(ctx context.Context, kind string, projectID int64, image string) (string, error) {
	if !database.ValidRunKind(kind) {
		return "", ErrUnknownKind
	}
	image = strings.TrimSpace(image)
	if image != "" && !ValidImage(image) {
		return "", &InputError{Msg: "Invalid Docker image name."}
	}
	return image, s.db.SetImage(ctx, projectID, kind, image)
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

// plan is a prepared run: what to execute and how to present it.
type plan struct {
	kind      string
	projectID int64
	dir       string
	args      []string
	shown     string // command as shown to the user
	image     string
	container string // Docker container name, if image is set
}

// prepare resolves the command and Docker settings of a run.
func (s *Service) prepare(ctx context.Context, kind string, projectID int64, dir string) (plan, error) {
	if !database.ValidRunKind(kind) {
		return plan{}, ErrUnknownKind
	}
	command, err := s.db.Command(ctx, projectID, kind)
	if err != nil {
		return plan{}, err
	}
	if command == "" {
		if sug := DetectKind(kind, dir); len(sug) > 0 {
			command = sug[0].Command
		}
	}
	args, err := SplitArgs(command)
	if err != nil || len(args) == 0 {
		return plan{}, ErrNoCommand
	}
	image, err := s.db.Image(ctx, projectID, kind)
	if err != nil {
		return plan{}, err
	}
	p := plan{kind: kind, projectID: projectID, dir: dir, args: args, shown: command, image: image}
	if image != "" {
		if _, err := exec.LookPath(dockerBin); err != nil {
			return plan{}, ErrDockerMissing
		}
		p.container = containerName()
		if p.args, err = dockerArgs(p.container, dir, image, kind == database.RunKindSecurity, args); err != nil {
			return plan{}, err
		}
		p.shown = "(docker " + image + ") " + command
	}
	return p, nil
}

// begin registers a run as in progress, or returns ErrBusy.
func (s *Service) begin(p plan, cancel context.CancelFunc) error {
	key := runKey{p.kind, p.projectID}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.running[key] != nil {
		return ErrBusy
	}
	s.running[key] = &activeRun{cancel: cancel, startedAt: time.Now(), command: p.shown}
	return nil
}

func (s *Service) end(p plan) {
	s.mu.Lock()
	delete(s.running, runKey{p.kind, p.projectID})
	s.mu.Unlock()
}

// Run executes the project's command of a kind in dir (or, if none is set,
// the first detected one), waits for it, and stores the result. Cancelling
// ctx stops the command and stores the result as stopped.
func (s *Service) Run(ctx context.Context, kind string, projectID int64, dir string) (database.CommandRun, error) {
	p, err := s.prepare(ctx, kind, projectID, dir)
	if err != nil {
		return database.CommandRun{}, err
	}
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	if err := s.begin(p, cancel); err != nil {
		return database.CommandRun{}, err
	}
	defer s.end(p)
	return s.execute(runCtx, p)
}

// Start runs the command in the background and returns immediately. Follow
// it with Status and end it early with Stop. The result is stored when it
// finishes, also if it was stopped.
func (s *Service) Start(kind string, projectID int64, dir string) error {
	p, err := s.prepare(s.ctx, kind, projectID, dir)
	if err != nil {
		return err
	}
	runCtx, cancel := context.WithCancel(s.ctx)
	if err := s.begin(p, cancel); err != nil {
		cancel()
		return err
	}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		defer cancel()
		defer s.end(p)
		if _, err := s.execute(runCtx, p); err != nil {
			slog.Warn("run failed", "kind", p.kind, "project", p.projectID, "err", err)
		}
	}()
	return nil
}

// Stop ends a run in progress. It reports whether one was running; the
// stopped result is stored shortly after.
func (s *Service) Stop(kind string, projectID int64) bool {
	s.mu.Lock()
	a := s.running[runKey{kind, projectID}]
	s.mu.Unlock()
	if a == nil {
		return false
	}
	a.cancel()
	return true
}

// Status reports the run of a kind in progress for the project, if any.
func (s *Service) Status(kind string, projectID int64) RunStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	a := s.running[runKey{kind, projectID}]
	if a == nil {
		return RunStatus{}
	}
	return RunStatus{Running: true, StartedAt: a.startedAt.UTC(), Command: a.command}
}

// execute runs a prepared command and stores its result.
func (s *Service) execute(ctx context.Context, p plan) (database.CommandRun, error) {
	var before ReportSnapshot
	if p.kind == database.RunKindTest {
		before = SnapshotReports(p.dir)
	}
	spec := Spec{Dir: p.dir, Args: p.args, Timeout: s.timeout}
	if p.kind == database.RunKindSecurity {
		spec.MaxOutput = securityMaxOutput
	}
	res, err := Run(ctx, spec)
	if err != nil {
		return database.CommandRun{}, err
	}
	if p.image != "" {
		if res.Status == StatusTimedOut || res.Status == StatusError || res.Status == StatusStopped {
			removeContainer(p.container) // killing the docker client leaves the container running
		}
		if hint := dockerHint(res); hint != "" && res.Error == "" {
			res.Error, res.Status = hint, StatusError // Docker itself failed; not a result of the tool
		}
		res.Command = p.shown
		// Tools print container paths; map them back to project files.
		res.Stdout = strings.ReplaceAll(res.Stdout, containerDir+"/", "")
		res.Stderr = strings.ReplaceAll(res.Stderr, containerDir+"/", "")
	}
	run := database.CommandRun{
		ProjectID: p.projectID, Kind: p.kind,
		Command: res.Command, Status: res.Status, ExitCode: res.ExitCode,
		DurationMS: res.Duration.Milliseconds(), Stdout: res.Stdout, Stderr: res.Stderr,
		Truncated: res.Truncated, Error: res.Error, StartedAt: res.StartedAt,
	}
	switch p.kind {
	case database.RunKindTest:
		run.Summary = ReadReports(p.dir, before)
	case database.RunKindLint:
		run.Lint = ParseLintOutput(p.dir, res.Stdout+"\n"+res.Stderr)
	case database.RunKindSecurity:
		run.Security = ParseSecurityOutput(res.Stdout, p.dir)
		// Findings fail the run even if the scanner exits 0 (Grype does).
		if run.Security != nil && run.Security.Total() > 0 && run.Status == StatusPassed {
			run.Status = StatusFailed
		}
		// Keep only the first DefaultMaxOutput bytes of each stream for display.
		if len(run.Stdout) > DefaultMaxOutput {
			run.Stdout, run.Truncated = run.Stdout[:DefaultMaxOutput], true
		}
		if len(run.Stderr) > DefaultMaxOutput {
			run.Stderr, run.Truncated = run.Stderr[:DefaultMaxOutput], true
		}
	}
	// Save with a context that survives cancellation, so a stopped run or a
	// run interrupted by shutdown is kept.
	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	return s.db.InsertRun(saveCtx, run)
}

// Running reports whether a run of a kind is in progress for the project.
func (s *Service) Running(kind string, projectID int64) bool {
	return s.Status(kind, projectID).Running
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

// History returns brief summaries of a kind's stored runs, newest first.
func (s *Service) History(ctx context.Context, kind string, projectID int64) ([]database.RunBrief, error) {
	if !database.ValidRunKind(kind) {
		return nil, ErrUnknownKind
	}
	return s.db.ListRuns(ctx, projectID, kind)
}

// Get returns one stored run; found is false if it does not exist.
func (s *Service) Get(ctx context.Context, kind string, projectID, runID int64) (database.CommandRun, bool, error) {
	if !database.ValidRunKind(kind) {
		return database.CommandRun{}, false, ErrUnknownKind
	}
	r, err := s.db.GetRun(ctx, projectID, kind, runID)
	if errors.Is(err, database.ErrNotFound) {
		return database.CommandRun{}, false, nil
	}
	return r, err == nil, err
}
