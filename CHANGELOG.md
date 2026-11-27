# Changelog

All notable changes to this project are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [0.1.0] - 2026-11-27

### Added

- Local HTTP server bound to `127.0.0.1:8080` by default, with configurable
  host, port and database path via `-host`, `-port`, `-db` flags or
  `HEPH_HOST`, `HEPH_PORT`, `HEPH_DB` environment variables.
- Graceful shutdown on Ctrl+C / SIGTERM.
- Web interface (dark theme) with dashboard, project list and project detail
  pages. Templates and static assets are embedded in the binary.
- Dashboard statistics: registered projects, missing directories, last
  registration.
- Project registration by absolute directory path, with validation (exists,
  is a directory, is readable) and duplicate prevention after path
  canonicalisation (cleaned, symlinks resolved).
- Project removal that deletes the registration only; project files are never
  modified.
- REST API: `GET/POST /api/projects`, `GET/DELETE /api/projects/{id}`,
  `GET /api/health`.
- SQLite storage via pure-Go `modernc.org/sqlite` (no cgo), with automatic
  initialisation and versioned schema migrations.
- Protection against DNS rebinding (Host header check when bound to loopback)
  and cross-origin state-changing requests.
- Tests for configuration, database, project registration and HTTP handlers.
- GitHub Actions workflow building and testing on Linux, Windows and macOS.

[Unreleased]: https://github.com/ssajaia/hephaestus/compare/v0.1.0...HEAD
[0.1.0]: https://github.com/ssajaia/hephaestus/releases/tag/v0.1.0
