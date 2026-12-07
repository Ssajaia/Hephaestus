package stress

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/ssajaia/hephaestus/internal/database"
)

// ErrBusy is returned when a stress test is already running. Only one test
// runs at a time across all projects to bound CPU, sockets and memory.
var ErrBusy = errors.New("a stress test is already running")

// Manager runs stress tests in the background and stores their results.
type Manager struct {
	db  *database.DB
	log *slog.Logger

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	mu      sync.Mutex
	current *active
}

type active struct {
	run     database.StressRun // configuration; results are read from rec
	rec     *recorder
	cancel  context.CancelFunc
	stopped bool
}

// NewManager returns a Manager. Call Close to stop a running test.
func NewManager(db *database.DB, log *slog.Logger) *Manager {
	ctx, cancel := context.WithCancel(context.Background())
	return &Manager{db: db, log: log, ctx: ctx, cancel: cancel}
}

// Start validates c and starts a test for the project in the background.
func (m *Manager) Start(ctx context.Context, projectID int64, c Config) (database.StressRun, error) {
	c, err := Validate(ctx, c)
	if err != nil {
		return database.StressRun{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.current != nil {
		return database.StressRun{}, ErrBusy
	}
	if m.ctx.Err() != nil {
		return database.StressRun{}, errors.New("stress manager is shut down")
	}
	now := time.Now()
	a := &active{
		run: database.StressRun{
			ProjectID: projectID, URL: c.URL, VUs: c.VUs, DurationS: c.DurationS,
			Status: database.StressRunning, StartedAt: now.UTC(), Series: []database.StressPoint{},
		},
		rec: &recorder{start: now},
	}
	runCtx, cancel := context.WithTimeout(m.ctx, time.Duration(c.DurationS)*time.Second)
	a.cancel = cancel
	m.current = a
	m.wg.Add(1)
	go m.execute(runCtx, c, a)
	return a.run, nil
}

func (m *Manager) execute(ctx context.Context, c Config, a *active) {
	defer m.wg.Done()
	defer a.cancel()
	run(ctx, c, a.rec)

	m.mu.Lock()
	res := a.run
	res.Status = database.StressDone
	if a.stopped || errors.Is(ctx.Err(), context.Canceled) {
		res.Status = database.StressStopped
	}
	a.rec.fill(&res, time.Now())
	if res.Requests > 0 && res.Failed == res.Requests {
		res.Status = database.StressError
	}
	m.mu.Unlock()

	// Save with a fresh context so a result is kept during shutdown.
	saveCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := m.db.InsertStressRun(saveCtx, res); err != nil {
		m.log.Warn("save stress run", "project", res.ProjectID, "err", err)
	}
	m.mu.Lock()
	m.current = nil
	m.mu.Unlock()
}

// Stop ends the project's running test early. It reports whether one was running.
func (m *Manager) Stop(projectID int64) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.current == nil || m.current.run.ProjectID != projectID {
		return false
	}
	m.current.stopped = true
	m.current.cancel()
	return true
}

// Running reports whether a test is running for the project.
func (m *Manager) Running(projectID int64) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.current != nil && m.current.run.ProjectID == projectID
}

// Status returns the running test with live results, or the latest stored
// one. found is false if the project has no tests.
func (m *Manager) Status(ctx context.Context, projectID int64) (database.StressRun, bool, error) {
	m.mu.Lock()
	if a := m.current; a != nil && a.run.ProjectID == projectID {
		res := a.run
		m.mu.Unlock()
		a.rec.fill(&res, time.Now())
		res.Error = "" // shown when the test ends
		return res, true, nil
	}
	m.mu.Unlock()
	r, err := m.db.LatestStressRun(ctx, projectID)
	if errors.Is(err, database.ErrNotFound) {
		return database.StressRun{}, false, nil
	}
	return r, err == nil, err
}

// Close stops a running test and waits until its result is saved.
func (m *Manager) Close() {
	m.cancel()
	m.wg.Wait()
}

// History returns a project's stored tests, newest first, without series.
func (m *Manager) History(ctx context.Context, projectID int64) ([]database.StressRun, error) {
	return m.db.ListStressRuns(ctx, projectID)
}

// Get returns one stored test of a project, or database.ErrNotFound.
func (m *Manager) Get(ctx context.Context, projectID, id int64) (database.StressRun, error) {
	return m.db.GetStressRun(ctx, projectID, id)
}
