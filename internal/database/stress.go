package database

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// Stress test statuses.
const (
	StressRunning = "running"
	StressDone    = "done"
	StressStopped = "stopped"
	StressError   = "error"
)

// keepStressRuns bounds stored stress test history per project.
const keepStressRuns = 20

// StressRun is the configuration and result of one stress test.
type StressRun struct {
	ID        int64         `json:"id"`
	ProjectID int64         `json:"projectId"`
	URL       string        `json:"url"`
	VUs       int           `json:"vus"`
	DurationS int           `json:"durationS"`
	Status    string        `json:"status"`
	Error     string        `json:"error,omitempty"`
	StartedAt time.Time     `json:"startedAt"`
	ElapsedMS int64         `json:"elapsedMs"`
	Requests  int64         `json:"requests"`
	Failed    int64         `json:"failed"` // transport errors and HTTP status >= 400
	RPS       float64       `json:"rps"`
	AvgMS     float64       `json:"avgMs"`
	P95MS     float64       `json:"p95Ms"`
	Series    []StressPoint `json:"series"` // one entry per elapsed second
}

// FailedPercent returns the share of failed requests.
func (r StressRun) FailedPercent() float64 {
	if r.Requests == 0 {
		return 0
	}
	return float64(r.Failed) * 100 / float64(r.Requests)
}

// StressPoint holds the requests completed during one second.
type StressPoint struct {
	Requests int     `json:"requests"`
	Failed   int     `json:"failed"`
	AvgMS    float64 `json:"avgMs"`
}

// InsertStressRun stores a finished stress test and prunes old ones.
func (db *DB) InsertStressRun(ctx context.Context, r StressRun) (StressRun, error) {
	r.StartedAt = r.StartedAt.UTC()
	b, err := json.Marshal(r)
	if err != nil {
		return StressRun{}, fmt.Errorf("encode stress run: %w", err)
	}
	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return StressRun{}, fmt.Errorf("insert stress run: %w", err)
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `INSERT INTO stress_runs (project_id, result) VALUES (?, ?)`, r.ProjectID, string(b))
	if err != nil {
		return StressRun{}, fmt.Errorf("insert stress run: %w", err)
	}
	if r.ID, err = res.LastInsertId(); err != nil {
		return StressRun{}, fmt.Errorf("insert stress run: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		DELETE FROM stress_runs WHERE project_id = ? AND id NOT IN (
			SELECT id FROM stress_runs WHERE project_id = ? ORDER BY id DESC LIMIT ?)`,
		r.ProjectID, r.ProjectID, keepStressRuns); err != nil {
		return StressRun{}, fmt.Errorf("prune stress runs: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return StressRun{}, fmt.Errorf("insert stress run: %w", err)
	}
	return r, nil
}

// LatestStressRun returns a project's most recent stress test, or ErrNotFound.
func (db *DB) LatestStressRun(ctx context.Context, projectID int64) (StressRun, error) {
	var id int64
	var result string
	err := db.sql.QueryRowContext(ctx,
		`SELECT id, result FROM stress_runs WHERE project_id = ? ORDER BY id DESC LIMIT 1`, projectID).
		Scan(&id, &result)
	if errors.Is(err, sql.ErrNoRows) {
		return StressRun{}, ErrNotFound
	}
	if err != nil {
		return StressRun{}, fmt.Errorf("latest stress run: %w", err)
	}
	var r StressRun
	if err := json.Unmarshal([]byte(result), &r); err != nil {
		return StressRun{}, fmt.Errorf("decode stress run: %w", err)
	}
	r.ID = id
	return r, nil
}

// ListStressRuns returns a project's stored stress tests, newest first,
// without their per-second series.
func (db *DB) ListStressRuns(ctx context.Context, projectID int64) ([]StressRun, error) {
	rows, err := db.sql.QueryContext(ctx,
		`SELECT id, result FROM stress_runs WHERE project_id = ? ORDER BY id DESC`, projectID)
	if err != nil {
		return nil, fmt.Errorf("list stress runs: %w", err)
	}
	defer rows.Close()
	out := []StressRun{}
	for rows.Next() {
		var id int64
		var result string
		if err := rows.Scan(&id, &result); err != nil {
			return nil, fmt.Errorf("scan stress run: %w", err)
		}
		var r StressRun
		if err := json.Unmarshal([]byte(result), &r); err != nil {
			return nil, fmt.Errorf("decode stress run: %w", err)
		}
		r.ID, r.Series = id, nil
		out = append(out, r)
	}
	return out, rows.Err()
}

// GetStressRun returns one stored stress test of a project, or ErrNotFound.
func (db *DB) GetStressRun(ctx context.Context, projectID, id int64) (StressRun, error) {
	var result string
	err := db.sql.QueryRowContext(ctx,
		`SELECT result FROM stress_runs WHERE project_id = ? AND id = ?`, projectID, id).Scan(&result)
	if errors.Is(err, sql.ErrNoRows) {
		return StressRun{}, ErrNotFound
	}
	if err != nil {
		return StressRun{}, fmt.Errorf("get stress run: %w", err)
	}
	var r StressRun
	if err := json.Unmarshal([]byte(result), &r); err != nil {
		return StressRun{}, fmt.Errorf("decode stress run: %w", err)
	}
	r.ID = id
	return r, nil
}
