package database

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"
)

// Docker scan target kinds and results.
const (
	DockerKindDockerfile = "dockerfile" // Dockerfile misconfigurations in a directory or file
	DockerKindImage      = "image"      // vulnerabilities in an image
	DockerScanOK         = "ok"
	DockerScanError      = "error"
)

// DockerScan is the latest scan of one target (a project's Dockerfiles, one
// Dockerfile, or one image).
type DockerScan struct {
	ID         int64            `json:"id"`
	Kind       string           `json:"kind"`
	Target     string           `json:"target"`
	Origin     string           `json:"origin"` // where the target came from, e.g. a project name
	ProjectID  *int64           `json:"projectId"`
	Status     string           `json:"status"`
	Error      string           `json:"error,omitempty"`
	StartedAt  time.Time        `json:"startedAt"`
	DurationMS int64            `json:"durationMs"`
	Summary    *SecuritySummary `json:"summary"` // nil if the scan failed
}

// SaveDockerScan stores a scan, replacing the previous result of the same target.
func (db *DB) SaveDockerScan(ctx context.Context, s DockerScan) error {
	summary := ""
	if s.Summary != nil {
		b, err := json.Marshal(s.Summary)
		if err != nil {
			return fmt.Errorf("encode docker scan: %w", err)
		}
		summary = string(b)
	}
	_, err := db.sql.ExecContext(ctx, `
		INSERT INTO docker_scans (kind, target, origin, project_id, status, error, started_at, duration_ms, summary)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(kind, target) DO UPDATE SET origin = excluded.origin, project_id = excluded.project_id,
			status = excluded.status, error = excluded.error, started_at = excluded.started_at,
			duration_ms = excluded.duration_ms, summary = excluded.summary`,
		s.Kind, s.Target, s.Origin, s.ProjectID, s.Status, s.Error,
		s.StartedAt.UTC().Format(timeLayout), s.DurationMS, summary)
	if err != nil {
		return fmt.Errorf("save docker scan: %w", err)
	}
	return nil
}

// ListDockerScans returns all stored scans ordered by kind and target.
func (db *DB) ListDockerScans(ctx context.Context) ([]DockerScan, error) {
	rows, err := db.sql.QueryContext(ctx, `
		SELECT id, kind, target, origin, project_id, status, error, started_at, duration_ms, summary
		FROM docker_scans ORDER BY kind, target`)
	if err != nil {
		return nil, fmt.Errorf("list docker scans: %w", err)
	}
	defer rows.Close()
	out := []DockerScan{}
	for rows.Next() {
		var s DockerScan
		var pid sql.NullInt64
		var started, summary string
		if err := rows.Scan(&s.ID, &s.Kind, &s.Target, &s.Origin, &pid, &s.Status, &s.Error, &started, &s.DurationMS, &summary); err != nil {
			return nil, fmt.Errorf("scan docker scan: %w", err)
		}
		if pid.Valid {
			s.ProjectID = &pid.Int64
		}
		if s.StartedAt, err = time.Parse(timeLayout, started); err != nil {
			return nil, fmt.Errorf("parse started_at: %w", err)
		}
		if summary != "" {
			s.Summary = &SecuritySummary{}
			if err := json.Unmarshal([]byte(summary), s.Summary); err != nil {
				return nil, fmt.Errorf("decode docker scan summary: %w", err)
			}
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// DeleteDockerScan removes one stored scan or returns ErrNotFound.
func (db *DB) DeleteDockerScan(ctx context.Context, id int64) error {
	res, err := db.sql.ExecContext(ctx, `DELETE FROM docker_scans WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("delete docker scan: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil {
		return fmt.Errorf("delete docker scan: %w", err)
	} else if n == 0 {
		return ErrNotFound
	}
	return nil
}
