package database

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// RunKindTest identifies test executions. Future runners (lint, build) add
// their own kinds and reuse the same table.
const RunKindTest = "test"

// keepRunsPerKind bounds stored history per project and kind.
const keepRunsPerKind = 20

// CommandRun is a stored, completed command execution.
type CommandRun struct {
	ID         int64        `json:"id"`
	ProjectID  int64        `json:"projectId"`
	Kind       string       `json:"kind"`
	Command    string       `json:"command"`
	Status     string       `json:"status"`
	ExitCode   int          `json:"exitCode"`
	DurationMS int64        `json:"durationMs"`
	Stdout     string       `json:"stdout"`
	Stderr     string       `json:"stderr"`
	Truncated  bool         `json:"truncated"`
	Error      string       `json:"error,omitempty"`
	StartedAt  time.Time    `json:"startedAt"`
	Summary    *TestSummary `json:"summary"` // nil if no test reports were found
}

// TestCommand returns the configured test command for a project ("" if unset).
func (db *DB) TestCommand(ctx context.Context, projectID int64) (string, error) {
	var cmd string
	err := db.sql.QueryRowContext(ctx, `SELECT test_command FROM projects WHERE id = ?`, projectID).Scan(&cmd)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("get test command: %w", err)
	}
	return cmd, nil
}

// SetTestCommand stores a project's test command.
func (db *DB) SetTestCommand(ctx context.Context, projectID int64, command string) error {
	res, err := db.sql.ExecContext(ctx, `UPDATE projects SET test_command = ? WHERE id = ?`, command, projectID)
	if err != nil {
		return fmt.Errorf("set test command: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil {
		return fmt.Errorf("set test command: %w", err)
	} else if n == 0 {
		return ErrNotFound
	}
	return nil
}

// InsertRun stores a completed run and prunes old runs of the same kind.
func (db *DB) InsertRun(ctx context.Context, r CommandRun) (CommandRun, error) {
	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return CommandRun{}, fmt.Errorf("insert run: %w", err)
	}
	defer tx.Rollback()
	summary := ""
	if r.Summary != nil {
		b, err := json.Marshal(r.Summary)
		if err != nil {
			return CommandRun{}, fmt.Errorf("encode summary: %w", err)
		}
		summary = string(b)
	}
	res, err := tx.ExecContext(ctx, `
		INSERT INTO command_runs (project_id, kind, command, status, exit_code, duration_ms, stdout, stderr, truncated, error, started_at, summary)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		r.ProjectID, r.Kind, r.Command, r.Status, r.ExitCode, r.DurationMS, r.Stdout, r.Stderr, r.Truncated, r.Error,
		r.StartedAt.UTC().Format(timeLayout), summary)
	if err != nil {
		return CommandRun{}, fmt.Errorf("insert run: %w", err)
	}
	if r.ID, err = res.LastInsertId(); err != nil {
		return CommandRun{}, fmt.Errorf("insert run: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		DELETE FROM command_runs WHERE project_id = ? AND kind = ? AND id NOT IN (
			SELECT id FROM command_runs WHERE project_id = ? AND kind = ? ORDER BY id DESC LIMIT ?)`,
		r.ProjectID, r.Kind, r.ProjectID, r.Kind, keepRunsPerKind); err != nil {
		return CommandRun{}, fmt.Errorf("prune runs: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return CommandRun{}, fmt.Errorf("insert run: %w", err)
	}
	r.StartedAt = r.StartedAt.UTC()
	return r, nil
}

// LatestRun returns the most recent run of a kind for a project, or ErrNotFound.
func (db *DB) LatestRun(ctx context.Context, projectID int64, kind string) (CommandRun, error) {
	var r CommandRun
	var started, summary string
	err := db.sql.QueryRowContext(ctx, `
		SELECT id, project_id, kind, command, status, exit_code, duration_ms, stdout, stderr, truncated, error, started_at, summary
		FROM command_runs WHERE project_id = ? AND kind = ? ORDER BY id DESC LIMIT 1`, projectID, kind).
		Scan(&r.ID, &r.ProjectID, &r.Kind, &r.Command, &r.Status, &r.ExitCode, &r.DurationMS,
			&r.Stdout, &r.Stderr, &r.Truncated, &r.Error, &started, &summary)
	if errors.Is(err, sql.ErrNoRows) {
		return CommandRun{}, ErrNotFound
	}
	if err != nil {
		return CommandRun{}, fmt.Errorf("latest run: %w", err)
	}
	if r.StartedAt, err = time.Parse(timeLayout, started); err != nil {
		return CommandRun{}, fmt.Errorf("parse started_at: %w", err)
	}
	if summary != "" {
		r.Summary = &TestSummary{}
		if err := json.Unmarshal([]byte(summary), r.Summary); err != nil {
			return CommandRun{}, fmt.Errorf("decode summary: %w", err)
		}
	}
	return r, nil
}

// TestSummary is a structured result parsed from test reports.
type TestSummary struct {
	Total    int           `json:"total"`
	Passed   int           `json:"passed"`
	Failed   int           `json:"failed"` // failures and errors
	Skipped  int           `json:"skipped"`
	Failures []TestFailure `json:"failures"` // capped list
	Cases    []TestCase    `json:"cases"`    // every test in report order, capped
}

// Test case statuses.
const (
	CasePassed  = "passed"
	CaseFailed  = "failed"
	CaseSkipped = "skipped"
)

// TestCase is one test from a report.
type TestCase struct {
	Class   string  `json:"class"`
	Name    string  `json:"name"`
	Status  string  `json:"status"`
	Seconds float64 `json:"seconds"`
	Message string  `json:"message,omitempty"`
}

// TestFailure identifies one failing test.
type TestFailure struct {
	Class   string `json:"class"`
	Name    string `json:"name"`
	Message string `json:"message"`
}
