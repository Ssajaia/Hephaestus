// Package database owns the SQLite connection, schema and queries.
package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite" // pure-Go SQLite driver, registers "sqlite"
)

// ErrNotFound is returned when a requested row does not exist.
var ErrNotFound = errors.New("not found")

// ErrDuplicate is returned when a unique constraint is violated.
var ErrDuplicate = errors.New("already exists")

// Project is a registered project row.
type Project struct {
	ID           int64     `json:"id"`
	Name         string    `json:"name"`
	Path         string    `json:"path"`
	RegisteredAt time.Time `json:"registeredAt"`
}

// DB wraps the SQLite handle.
type DB struct {
	sql *sql.DB
}

// migrations are applied in order; PRAGMA user_version tracks progress.
// Append new entries; never edit existing ones.
var migrations = []string{
	`CREATE TABLE projects (
		id            INTEGER PRIMARY KEY AUTOINCREMENT,
		name          TEXT    NOT NULL,
		path          TEXT    NOT NULL UNIQUE,
		registered_at TEXT    NOT NULL
	);`,
	`CREATE TABLE language_analysis (
		project_id  INTEGER PRIMARY KEY REFERENCES projects(id) ON DELETE CASCADE,
		status      TEXT    NOT NULL,
		error       TEXT    NOT NULL DEFAULT '',
		started_at  TEXT    NOT NULL,
		analyzed_at TEXT,
		files       INTEGER NOT NULL DEFAULT 0,
		skipped     INTEGER NOT NULL DEFAULT 0
	);`,
	`CREATE TABLE language_stats (
		project_id INTEGER NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
		language   TEXT    NOT NULL,
		bytes      INTEGER NOT NULL,
		percentage REAL    NOT NULL,
		PRIMARY KEY (project_id, language)
	);`,
	`ALTER TABLE projects ADD COLUMN test_command TEXT NOT NULL DEFAULT '';`,
	`CREATE TABLE command_runs (
		id          INTEGER PRIMARY KEY AUTOINCREMENT,
		project_id  INTEGER NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
		kind        TEXT    NOT NULL,
		command     TEXT    NOT NULL,
		status      TEXT    NOT NULL,
		exit_code   INTEGER NOT NULL,
		duration_ms INTEGER NOT NULL,
		stdout      TEXT    NOT NULL,
		stderr      TEXT    NOT NULL,
		truncated   INTEGER NOT NULL DEFAULT 0,
		error       TEXT    NOT NULL DEFAULT '',
		started_at  TEXT    NOT NULL
	);`,
	`CREATE INDEX command_runs_project_kind ON command_runs (project_id, kind, id);`,
	`ALTER TABLE command_runs ADD COLUMN summary TEXT NOT NULL DEFAULT '';`,
	`ALTER TABLE projects ADD COLUMN lint_command TEXT NOT NULL DEFAULT '';`,
	`ALTER TABLE command_runs ADD COLUMN lint_summary TEXT NOT NULL DEFAULT '';`,
	`CREATE TABLE stress_runs (
		id         INTEGER PRIMARY KEY AUTOINCREMENT,
		project_id INTEGER NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
		result     TEXT    NOT NULL
	);`,
	`ALTER TABLE projects ADD COLUMN security_command TEXT NOT NULL DEFAULT '';`,
	`ALTER TABLE command_runs ADD COLUMN security_summary TEXT NOT NULL DEFAULT '';`,
	`ALTER TABLE projects ADD COLUMN test_image TEXT NOT NULL DEFAULT '';`,
	`ALTER TABLE projects ADD COLUMN lint_image TEXT NOT NULL DEFAULT '';`,
	`ALTER TABLE projects ADD COLUMN security_image TEXT NOT NULL DEFAULT '';`,
	`CREATE TABLE docker_scans (
		id          INTEGER PRIMARY KEY AUTOINCREMENT,
		kind        TEXT    NOT NULL,
		target      TEXT    NOT NULL,
		origin      TEXT    NOT NULL DEFAULT '',
		project_id  INTEGER REFERENCES projects(id) ON DELETE CASCADE,
		status      TEXT    NOT NULL,
		error       TEXT    NOT NULL DEFAULT '',
		started_at  TEXT    NOT NULL,
		duration_ms INTEGER NOT NULL,
		summary     TEXT    NOT NULL DEFAULT '',
		UNIQUE (kind, target)
	);`,
}

// Open opens (creating if necessary) the database at path and applies migrations.
func Open(path string) (*DB, error) {
	if dir := filepath.Dir(path); dir != "" {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			return nil, fmt.Errorf("create database directory %q: %w", dir, err)
		}
	}
	dsn := "file:" + path + "?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)"
	sqlDB, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open database %q: %w", path, err)
	}
	sqlDB.SetMaxOpenConns(1) // SQLite allows a single writer; keep it simple.
	if err := sqlDB.Ping(); err != nil {
		sqlDB.Close()
		return nil, fmt.Errorf("connect to database %q: %w", path, err)
	}
	db := &DB{sql: sqlDB}
	if err := db.migrate(context.Background()); err != nil {
		sqlDB.Close()
		return nil, err
	}
	return db, nil
}

// Close releases the database handle.
func (db *DB) Close() error { return db.sql.Close() }

// SchemaVersion returns the applied schema version.
func (db *DB) SchemaVersion(ctx context.Context) (int, error) {
	var v int
	err := db.sql.QueryRowContext(ctx, "PRAGMA user_version").Scan(&v)
	return v, err
}

func (db *DB) migrate(ctx context.Context) error {
	current, err := db.SchemaVersion(ctx)
	if err != nil {
		return fmt.Errorf("read schema version: %w", err)
	}
	if current > len(migrations) {
		return fmt.Errorf("database schema version %d is newer than this build supports (%d)", current, len(migrations))
	}
	for i := current; i < len(migrations); i++ {
		tx, err := db.sql.BeginTx(ctx, nil)
		if err != nil {
			return fmt.Errorf("begin migration %d: %w", i+1, err)
		}
		if _, err := tx.ExecContext(ctx, migrations[i]); err != nil {
			tx.Rollback()
			return fmt.Errorf("apply migration %d: %w", i+1, err)
		}
		if _, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", i+1)); err != nil {
			tx.Rollback()
			return fmt.Errorf("record migration %d: %w", i+1, err)
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("commit migration %d: %w", i+1, err)
		}
	}
	return nil
}

// sqliteConstraintUnique is SQLite's extended result code SQLITE_CONSTRAINT_UNIQUE.
const sqliteConstraintUnique = 2067

func isUniqueViolation(err error) bool {
	var coded interface{ Code() int }
	if errors.As(err, &coded) && coded.Code() == sqliteConstraintUnique {
		return true
	}
	return strings.Contains(err.Error(), "UNIQUE constraint failed")
}

const timeLayout = time.RFC3339Nano

// InsertProject stores a new project and returns it with its ID.
func (db *DB) InsertProject(ctx context.Context, name, path string, at time.Time) (Project, error) {
	at = at.UTC()
	res, err := db.sql.ExecContext(ctx,
		"INSERT INTO projects (name, path, registered_at) VALUES (?, ?, ?)",
		name, path, at.Format(timeLayout))
	if err != nil {
		if isUniqueViolation(err) {
			return Project{}, ErrDuplicate
		}
		return Project{}, fmt.Errorf("insert project: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Project{}, fmt.Errorf("insert project: %w", err)
	}
	return Project{ID: id, Name: name, Path: path, RegisteredAt: at}, nil
}

// ListProjects returns all projects ordered by name.
func (db *DB) ListProjects(ctx context.Context) ([]Project, error) {
	rows, err := db.sql.QueryContext(ctx,
		"SELECT id, name, path, registered_at FROM projects ORDER BY name COLLATE NOCASE, id")
	if err != nil {
		return nil, fmt.Errorf("list projects: %w", err)
	}
	defer rows.Close()
	projects := []Project{}
	for rows.Next() {
		p, err := scanProject(rows)
		if err != nil {
			return nil, err
		}
		projects = append(projects, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list projects: %w", err)
	}
	return projects, nil
}

// GetProject returns the project with the given ID or ErrNotFound.
func (db *DB) GetProject(ctx context.Context, id int64) (Project, error) {
	row := db.sql.QueryRowContext(ctx,
		"SELECT id, name, path, registered_at FROM projects WHERE id = ?", id)
	p, err := scanProject(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Project{}, ErrNotFound
	}
	return p, err
}

// DeleteProject removes a project row or returns ErrNotFound.
func (db *DB) DeleteProject(ctx context.Context, id int64) error {
	res, err := db.sql.ExecContext(ctx, "DELETE FROM projects WHERE id = ?", id)
	if err != nil {
		return fmt.Errorf("delete project: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("delete project: %w", err)
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

type scanner interface{ Scan(dest ...any) error }

func scanProject(s scanner) (Project, error) {
	var p Project
	var at string
	if err := s.Scan(&p.ID, &p.Name, &p.Path, &at); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Project{}, err
		}
		return Project{}, fmt.Errorf("scan project: %w", err)
	}
	t, err := time.Parse(timeLayout, at)
	if err != nil {
		return Project{}, fmt.Errorf("parse registered_at %q: %w", at, err)
	}
	p.RegisteredAt = t
	return p, nil
}
