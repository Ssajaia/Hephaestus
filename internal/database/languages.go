package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// Analysis statuses.
const (
	AnalysisRunning = "running"
	AnalysisDone    = "done"
	AnalysisFailed  = "failed"
)

// LanguageStat is the stored result for one language of one project.
type LanguageStat struct {
	Language string  `json:"language"`
	Bytes    int64   `json:"bytes"`
	Percent  float64 `json:"percent"`
}

// LanguageAnalysis is the stored analysis state and latest successful results.
type LanguageAnalysis struct {
	ProjectID  int64          `json:"projectId"`
	Status     string         `json:"status"`
	Error      string         `json:"error,omitempty"`
	StartedAt  time.Time      `json:"startedAt"`
	AnalyzedAt *time.Time     `json:"analyzedAt"` // last successful analysis; nil if never
	Files      int            `json:"files"`
	Skipped    int            `json:"skipped"`
	Stats      []LanguageStat `json:"stats"`
}

// MarkAnalysisRunning records that an analysis has started. Previous results
// are kept until the new analysis completes.
func (db *DB) MarkAnalysisRunning(ctx context.Context, projectID int64, at time.Time) error {
	_, err := db.sql.ExecContext(ctx, `
		INSERT INTO language_analysis (project_id, status, error, started_at)
		VALUES (?, ?, '', ?)
		ON CONFLICT(project_id) DO UPDATE SET status = excluded.status, error = '', started_at = excluded.started_at`,
		projectID, AnalysisRunning, at.UTC().Format(timeLayout))
	if err != nil {
		return fmt.Errorf("mark analysis running: %w", err)
	}
	return nil
}

// MarkAnalysisFailed records a failed analysis. Previous results are kept.
func (db *DB) MarkAnalysisFailed(ctx context.Context, projectID int64, msg string) error {
	_, err := db.sql.ExecContext(ctx,
		`UPDATE language_analysis SET status = ?, error = ? WHERE project_id = ?`,
		AnalysisFailed, msg, projectID)
	if err != nil {
		return fmt.Errorf("mark analysis failed: %w", err)
	}
	return nil
}

// SaveLanguageStats atomically replaces a project's language statistics and
// marks the analysis as done.
func (db *DB) SaveLanguageStats(ctx context.Context, projectID int64, at time.Time, files, skipped int, stats []LanguageStat) error {
	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("save language stats: %w", err)
	}
	defer tx.Rollback()

	if _, err := tx.ExecContext(ctx, `DELETE FROM language_stats WHERE project_id = ?`, projectID); err != nil {
		return fmt.Errorf("save language stats: %w", err)
	}
	for _, s := range stats {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO language_stats (project_id, language, bytes, percentage) VALUES (?, ?, ?, ?)`,
			projectID, s.Language, s.Bytes, s.Percent); err != nil {
			return fmt.Errorf("save language stats: %w", err)
		}
	}
	ts := at.UTC().Format(timeLayout)
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO language_analysis (project_id, status, error, started_at, analyzed_at, files, skipped)
		VALUES (?, ?, '', ?, ?, ?, ?)
		ON CONFLICT(project_id) DO UPDATE SET status = excluded.status, error = '',
			analyzed_at = excluded.analyzed_at, files = excluded.files, skipped = excluded.skipped`,
		projectID, AnalysisDone, ts, ts, files, skipped); err != nil {
		return fmt.Errorf("save language stats: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("save language stats: %w", err)
	}
	return nil
}

// GetLanguageAnalysis returns a project's analysis or ErrNotFound if the
// project has never been analyzed.
func (db *DB) GetLanguageAnalysis(ctx context.Context, projectID int64) (LanguageAnalysis, error) {
	a := LanguageAnalysis{ProjectID: projectID, Stats: []LanguageStat{}}
	var started string
	var analyzed sql.NullString
	err := db.sql.QueryRowContext(ctx, `
		SELECT status, error, started_at, analyzed_at, files, skipped
		FROM language_analysis WHERE project_id = ?`, projectID).
		Scan(&a.Status, &a.Error, &started, &analyzed, &a.Files, &a.Skipped)
	if errors.Is(err, sql.ErrNoRows) {
		return LanguageAnalysis{}, ErrNotFound
	}
	if err != nil {
		return LanguageAnalysis{}, fmt.Errorf("get language analysis: %w", err)
	}
	if a.StartedAt, err = time.Parse(timeLayout, started); err != nil {
		return LanguageAnalysis{}, fmt.Errorf("parse started_at: %w", err)
	}
	if analyzed.Valid {
		t, err := time.Parse(timeLayout, analyzed.String)
		if err != nil {
			return LanguageAnalysis{}, fmt.Errorf("parse analyzed_at: %w", err)
		}
		a.AnalyzedAt = &t
	}

	rows, err := db.sql.QueryContext(ctx, `
		SELECT language, bytes, percentage FROM language_stats
		WHERE project_id = ? ORDER BY bytes DESC, language`, projectID)
	if err != nil {
		return LanguageAnalysis{}, fmt.Errorf("get language stats: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var s LanguageStat
		if err := rows.Scan(&s.Language, &s.Bytes, &s.Percent); err != nil {
			return LanguageAnalysis{}, fmt.Errorf("scan language stat: %w", err)
		}
		a.Stats = append(a.Stats, s)
	}
	if err := rows.Err(); err != nil {
		return LanguageAnalysis{}, fmt.Errorf("get language stats: %w", err)
	}
	return a, nil
}

// FailInterruptedAnalyses marks analyses left "running" by a previous process
// (e.g. after a crash) as failed. Returns how many were updated.
func (db *DB) FailInterruptedAnalyses(ctx context.Context) (int64, error) {
	res, err := db.sql.ExecContext(ctx,
		`UPDATE language_analysis SET status = ?, error = ? WHERE status = ?`,
		AnalysisFailed, "Analysis was interrupted. Rescan to try again.", AnalysisRunning)
	if err != nil {
		return 0, fmt.Errorf("reset interrupted analyses: %w", err)
	}
	return res.RowsAffected()
}

// ProjectsWithoutAnalysis returns projects that have never been analyzed.
func (db *DB) ProjectsWithoutAnalysis(ctx context.Context) ([]Project, error) {
	rows, err := db.sql.QueryContext(ctx, `
		SELECT p.id, p.name, p.path, p.registered_at FROM projects p
		LEFT JOIN language_analysis a ON a.project_id = p.id
		WHERE a.project_id IS NULL ORDER BY p.id`)
	if err != nil {
		return nil, fmt.Errorf("list unanalyzed projects: %w", err)
	}
	defer rows.Close()
	var out []Project
	for rows.Next() {
		p, err := scanProject(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}
