package database

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// Run kinds. Each kind has its own stored command and run history.
const (
	RunKindTest     = "test"
	RunKindLint     = "lint"
	RunKindSecurity = "security"
)

// commandColumns maps a run kind to the projects column holding its command.
// Only these fixed names are ever interpolated into SQL.
var commandColumns = map[string]string{
	RunKindTest:     "test_command",
	RunKindLint:     "lint_command",
	RunKindSecurity: "security_command",
}

// imageColumns maps a run kind to the projects column holding its Docker
// image ("" runs on the host). Only these fixed names are interpolated into SQL.
var imageColumns = map[string]string{
	RunKindTest:     "test_image",
	RunKindLint:     "lint_image",
	RunKindSecurity: "security_image",
}

// ValidRunKind reports whether kind is a known run kind.
func ValidRunKind(kind string) bool {
	_, ok := commandColumns[kind]
	return ok
}

// keepRunsPerKind bounds stored history per project and kind.
const keepRunsPerKind = 20

// CommandRun is a stored, completed command execution.
type CommandRun struct {
	ID         int64            `json:"id"`
	ProjectID  int64            `json:"projectId"`
	Kind       string           `json:"kind"`
	Command    string           `json:"command"`
	Status     string           `json:"status"`
	ExitCode   int              `json:"exitCode"`
	DurationMS int64            `json:"durationMs"`
	Stdout     string           `json:"stdout"`
	Stderr     string           `json:"stderr"`
	Truncated  bool             `json:"truncated"`
	Error      string           `json:"error,omitempty"`
	StartedAt  time.Time        `json:"startedAt"`
	Summary    *TestSummary     `json:"summary"`  // tests: nil if no reports were found
	Lint       *LintSummary     `json:"lint"`     // lint: nil if no issues could be parsed
	Security   *SecuritySummary `json:"security"` // security: nil if no report could be parsed
}

// Command returns the configured command of a kind for a project ("" if unset).
func (db *DB) Command(ctx context.Context, projectID int64, kind string) (string, error) {
	col, ok := commandColumns[kind]
	if !ok {
		return "", fmt.Errorf("unknown run kind %q", kind)
	}
	var cmd string
	err := db.sql.QueryRowContext(ctx, `SELECT `+col+` FROM projects WHERE id = ?`, projectID).Scan(&cmd)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("get %s command: %w", kind, err)
	}
	return cmd, nil
}

// SetCommand stores a project's command of a kind.
func (db *DB) SetCommand(ctx context.Context, projectID int64, kind, command string) error {
	col, ok := commandColumns[kind]
	if !ok {
		return fmt.Errorf("unknown run kind %q", kind)
	}
	res, err := db.sql.ExecContext(ctx, `UPDATE projects SET `+col+` = ? WHERE id = ?`, command, projectID)
	if err != nil {
		return fmt.Errorf("set %s command: %w", kind, err)
	}
	if n, err := res.RowsAffected(); err != nil {
		return fmt.Errorf("set %s command: %w", kind, err)
	} else if n == 0 {
		return ErrNotFound
	}
	return nil
}

// Image returns the Docker image configured for a kind ("" if unset).
func (db *DB) Image(ctx context.Context, projectID int64, kind string) (string, error) {
	col, ok := imageColumns[kind]
	if !ok {
		return "", fmt.Errorf("unknown run kind %q", kind)
	}
	var img string
	err := db.sql.QueryRowContext(ctx, `SELECT `+col+` FROM projects WHERE id = ?`, projectID).Scan(&img)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("get %s image: %w", kind, err)
	}
	return img, nil
}

// SetImage stores the Docker image of a kind for a project.
func (db *DB) SetImage(ctx context.Context, projectID int64, kind, image string) error {
	col, ok := imageColumns[kind]
	if !ok {
		return fmt.Errorf("unknown run kind %q", kind)
	}
	res, err := db.sql.ExecContext(ctx, `UPDATE projects SET `+col+` = ? WHERE id = ?`, image, projectID)
	if err != nil {
		return fmt.Errorf("set %s image: %w", kind, err)
	}
	if n, err := res.RowsAffected(); err != nil {
		return fmt.Errorf("set %s image: %w", kind, err)
	} else if n == 0 {
		return ErrNotFound
	}
	return nil
}

// TestCommand returns the configured test command for a project.
func (db *DB) TestCommand(ctx context.Context, projectID int64) (string, error) {
	return db.Command(ctx, projectID, RunKindTest)
}

// SetTestCommand stores a project's test command.
func (db *DB) SetTestCommand(ctx context.Context, projectID int64, command string) error {
	return db.SetCommand(ctx, projectID, RunKindTest, command)
}

// InsertRun stores a completed run and prunes old runs of the same kind.
func (db *DB) InsertRun(ctx context.Context, r CommandRun) (CommandRun, error) {
	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return CommandRun{}, fmt.Errorf("insert run: %w", err)
	}
	defer tx.Rollback()
	summary, err := encodeJSON(r.Summary)
	if err != nil {
		return CommandRun{}, err
	}
	lint, err := encodeJSON(r.Lint)
	if err != nil {
		return CommandRun{}, err
	}
	security, err := encodeJSON(r.Security)
	if err != nil {
		return CommandRun{}, err
	}
	res, err := tx.ExecContext(ctx, `
		INSERT INTO command_runs (project_id, kind, command, status, exit_code, duration_ms, stdout, stderr, truncated, error, started_at, summary, lint_summary, security_summary)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		r.ProjectID, r.Kind, r.Command, r.Status, r.ExitCode, r.DurationMS, r.Stdout, r.Stderr, r.Truncated, r.Error,
		r.StartedAt.UTC().Format(timeLayout), summary, lint, security)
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

const runColumns = `id, project_id, kind, command, status, exit_code, duration_ms, stdout, stderr, truncated, error, started_at, summary, lint_summary, security_summary`

type rowScanner interface{ Scan(dest ...any) error }

// scanRun reads a row selected with runColumns.
func scanRun(row rowScanner) (CommandRun, error) {
	var r CommandRun
	var started, summary, lint, security string
	err := row.Scan(&r.ID, &r.ProjectID, &r.Kind, &r.Command, &r.Status, &r.ExitCode, &r.DurationMS,
		&r.Stdout, &r.Stderr, &r.Truncated, &r.Error, &started, &summary, &lint, &security)
	if errors.Is(err, sql.ErrNoRows) {
		return CommandRun{}, ErrNotFound
	}
	if err != nil {
		return CommandRun{}, fmt.Errorf("scan run: %w", err)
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
	if lint != "" {
		r.Lint = &LintSummary{}
		if err := json.Unmarshal([]byte(lint), r.Lint); err != nil {
			return CommandRun{}, fmt.Errorf("decode lint summary: %w", err)
		}
	}
	if security != "" {
		r.Security = &SecuritySummary{}
		if err := json.Unmarshal([]byte(security), r.Security); err != nil {
			return CommandRun{}, fmt.Errorf("decode security summary: %w", err)
		}
	}
	return r, nil
}

// LatestRun returns the most recent run of a kind for a project, or ErrNotFound.
func (db *DB) LatestRun(ctx context.Context, projectID int64, kind string) (CommandRun, error) {
	return scanRun(db.sql.QueryRowContext(ctx,
		`SELECT `+runColumns+` FROM command_runs WHERE project_id = ? AND kind = ? ORDER BY id DESC LIMIT 1`,
		projectID, kind))
}

// GetRun returns one run of a project and kind, or ErrNotFound.
func (db *DB) GetRun(ctx context.Context, projectID int64, kind string, id int64) (CommandRun, error) {
	return scanRun(db.sql.QueryRowContext(ctx,
		`SELECT `+runColumns+` FROM command_runs WHERE project_id = ? AND kind = ? AND id = ?`,
		projectID, kind, id))
}

// RunBrief is a run without its output and detail lists: enough to show a
// history row. The summaries keep their counts only.
type RunBrief struct {
	ID         int64            `json:"id"`
	Status     string           `json:"status"`
	ExitCode   int              `json:"exitCode"`
	DurationMS int64            `json:"durationMs"`
	StartedAt  time.Time        `json:"startedAt"`
	Command    string           `json:"command"`
	Summary    *TestSummary     `json:"summary"`
	Lint       *LintSummary     `json:"lint"`
	Security   *SecuritySummary `json:"security"`
}

// ListRuns returns a kind's stored runs for a project, newest first.
func (db *DB) ListRuns(ctx context.Context, projectID int64, kind string) ([]RunBrief, error) {
	rows, err := db.sql.QueryContext(ctx,
		`SELECT id, status, exit_code, duration_ms, started_at, command, summary, lint_summary, security_summary
		 FROM command_runs WHERE project_id = ? AND kind = ? ORDER BY id DESC`, projectID, kind)
	if err != nil {
		return nil, fmt.Errorf("list runs: %w", err)
	}
	defer rows.Close()
	out := []RunBrief{}
	for rows.Next() {
		var b RunBrief
		var started, summary, lint, security string
		if err := rows.Scan(&b.ID, &b.Status, &b.ExitCode, &b.DurationMS, &started, &b.Command, &summary, &lint, &security); err != nil {
			return nil, fmt.Errorf("scan run: %w", err)
		}
		if b.StartedAt, err = time.Parse(timeLayout, started); err != nil {
			return nil, fmt.Errorf("parse started_at: %w", err)
		}
		if summary != "" {
			b.Summary = &TestSummary{}
			if err := json.Unmarshal([]byte(summary), b.Summary); err != nil {
				return nil, fmt.Errorf("decode summary: %w", err)
			}
			b.Summary.Cases, b.Summary.Failures = nil, nil
		}
		if lint != "" {
			b.Lint = &LintSummary{}
			if err := json.Unmarshal([]byte(lint), b.Lint); err != nil {
				return nil, fmt.Errorf("decode lint summary: %w", err)
			}
			b.Lint.Issues = nil
		}
		if security != "" {
			b.Security = &SecuritySummary{}
			if err := json.Unmarshal([]byte(security), b.Security); err != nil {
				return nil, fmt.Errorf("decode security summary: %w", err)
			}
			b.Security.Findings = nil
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// encodeJSON returns "" for a nil pointer, otherwise its JSON encoding.
func encodeJSON[T any](v *T) (string, error) {
	if v == nil {
		return "", nil
	}
	b, err := json.Marshal(v)
	if err != nil {
		return "", fmt.Errorf("encode run details: %w", err)
	}
	return string(b), nil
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

// Lint issue severities.
const (
	SeverityError   = "error"
	SeverityWarning = "warning"
	SeverityInfo    = "info"
)

// LintSummary is the structured result parsed from linter output.
type LintSummary struct {
	Errors   int         `json:"errors"`
	Warnings int         `json:"warnings"`
	Infos    int         `json:"infos"`
	Issues   []LintIssue `json:"issues"` // sorted by file and line, capped
}

// LintIssue is one problem reported by a linter.
type LintIssue struct {
	File     string `json:"file"` // relative to the project when inside it
	Line     int    `json:"line"`
	Column   int    `json:"column,omitempty"`
	Severity string `json:"severity"`
	Rule     string `json:"rule,omitempty"`
	Message  string `json:"message"`
}

// Security finding kinds.
const (
	FindingVulnerability = "vulnerability"
	FindingSecret        = "secret"
	FindingMisconfig     = "misconfig" // Dockerfile or infrastructure misconfiguration
)

// SecuritySummary is the structured result of a security scan.
type SecuritySummary struct {
	Critical int               `json:"critical"`
	High     int               `json:"high"`
	Medium   int               `json:"medium"`
	Low      int               `json:"low"`
	Unknown  int               `json:"unknown"`
	Findings []SecurityFinding `json:"findings"` // most severe first, capped
}

// Total returns the number of findings, including those not listed.
func (s SecuritySummary) Total() int { return s.Critical + s.High + s.Medium + s.Low + s.Unknown }

// SecurityFinding is one vulnerable package or exposed secret. The secret
// value itself is never stored.
type SecurityFinding struct {
	Kind      string `json:"kind"`
	Severity  string `json:"severity"` // critical, high, medium, low, unknown
	ID        string `json:"id"`       // CVE/GHSA ID or secret rule
	Title     string `json:"title,omitempty"`
	Target    string `json:"target"` // lockfile or file path
	Package   string `json:"package,omitempty"`
	Installed string `json:"installed,omitempty"`
	Fixed     string `json:"fixed,omitempty"`
	Line      int    `json:"line,omitempty"`
	URL       string `json:"url,omitempty"`
	Detail    string `json:"detail,omitempty"` // misconfiguration: how to fix it
}
