package languages

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/ssajaia/hephaestus/internal/database"
)

// maxConcurrentScans bounds disk load when several projects are analyzed at once.
const maxConcurrentScans = 2

// Analyzer runs scans in the background and persists their results. At most
// one scan per project runs at a time; duplicate requests are ignored.
type Analyzer struct {
	db  *database.DB
	log *slog.Logger
	now func() time.Time

	ctx    context.Context
	cancel context.CancelFunc
	sem    chan struct{}
	wg     sync.WaitGroup

	mu       sync.Mutex
	inFlight map[int64]bool
}

// NewAnalyzer returns an Analyzer. Call Close to stop running scans.
func NewAnalyzer(db *database.DB, log *slog.Logger) *Analyzer {
	ctx, cancel := context.WithCancel(context.Background())
	return &Analyzer{
		db: db, log: log, now: time.Now,
		ctx: ctx, cancel: cancel,
		sem:      make(chan struct{}, maxConcurrentScans),
		inFlight: map[int64]bool{},
	}
}

// Start begins analyzing a project in the background. The "running" status is
// persisted before Start returns, so callers can immediately show a loading
// state. It returns false if a scan for this project is already in progress.
func (a *Analyzer) Start(projectID int64, root string) (bool, error) {
	a.mu.Lock()
	if a.inFlight[projectID] {
		a.mu.Unlock()
		return false, nil
	}
	if a.ctx.Err() != nil {
		a.mu.Unlock()
		return false, errors.New("analyzer is shut down")
	}
	a.inFlight[projectID] = true
	a.wg.Add(1)
	a.mu.Unlock()

	if err := a.db.MarkAnalysisRunning(a.ctx, projectID, a.now()); err != nil {
		a.finish(projectID)
		return false, err
	}
	go a.run(projectID, root)
	return true, nil
}

// Running reports whether a scan for the project is in progress.
func (a *Analyzer) Running(projectID int64) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.inFlight[projectID]
}

func (a *Analyzer) finish(projectID int64) {
	a.mu.Lock()
	delete(a.inFlight, projectID)
	a.mu.Unlock()
	a.wg.Done()
}

func (a *Analyzer) run(projectID int64, root string) {
	defer a.finish(projectID)

	select {
	case a.sem <- struct{}{}:
		defer func() { <-a.sem }()
	case <-a.ctx.Done():
		return
	}

	start := time.Now()
	res, err := Scan(a.ctx, root)
	if errors.Is(err, context.Canceled) {
		return // shutting down; FailInterruptedAnalyses cleans up on next start
	}
	// Persist with a fresh context so a result computed just before shutdown
	// is not lost.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err != nil {
		a.log.Warn("language analysis failed", "project", projectID, "err", err)
		if dbErr := a.db.MarkAnalysisFailed(ctx, projectID, err.Error()); dbErr != nil {
			a.log.Error("record analysis failure", "project", projectID, "err", dbErr)
		}
		return
	}
	stats := make([]database.LanguageStat, len(res.Stats))
	for i, s := range res.Stats {
		stats[i] = database.LanguageStat{Language: s.Language, Bytes: s.Bytes, Percent: s.Percent}
	}
	if err := a.db.SaveLanguageStats(ctx, projectID, a.now(), res.Files, res.Skipped, stats); err != nil {
		// Most likely the project was removed during the scan.
		a.log.Warn("save language stats", "project", projectID, "err", err)
		return
	}
	a.log.Info("language analysis complete", "project", projectID,
		"files", res.Files, "skipped", res.Skipped, "duration", time.Since(start).Round(time.Millisecond))
}

// Resume prepares persisted state after startup: interrupted analyses are
// marked failed and projects never analyzed (e.g. registered before this
// feature existed) are queued once.
func (a *Analyzer) Resume(ctx context.Context) error {
	if _, err := a.db.FailInterruptedAnalyses(ctx); err != nil {
		return err
	}
	pending, err := a.db.ProjectsWithoutAnalysis(ctx)
	if err != nil {
		return err
	}
	for _, p := range pending {
		if _, err := a.Start(p.ID, p.Path); err != nil {
			a.log.Warn("queue language analysis", "project", p.ID, "err", err)
		}
	}
	return nil
}

// Wait blocks until all running scans have finished.
func (a *Analyzer) Wait() { a.wg.Wait() }

// Close cancels running scans and waits for them to stop.
func (a *Analyzer) Close() {
	a.mu.Lock()
	a.cancel()
	a.mu.Unlock()
	a.wg.Wait()
}

// Result returns the stored analysis for a project. found is false if the
// project has never been analyzed.
func (a *Analyzer) Result(ctx context.Context, projectID int64) (database.LanguageAnalysis, bool, error) {
	res, err := a.db.GetLanguageAnalysis(ctx, projectID)
	if errors.Is(err, database.ErrNotFound) {
		return database.LanguageAnalysis{}, false, nil
	}
	if err != nil {
		return database.LanguageAnalysis{}, false, err
	}
	return res, true, nil
}
