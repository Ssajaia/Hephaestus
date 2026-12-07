# Changelog

All notable changes to this project are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [0.8.0] - 2026-12-07

### Added

- `-version` flag (and `--version`) prints the build version and exits. A
  release binary reports its tag (e.g. `heph v0.8.0`); a plain `go build`
  reports `heph dev`.
- A migration upgrade test that creates a database the way v0.1.0 would have
  left it (only the first four migrations applied), opens it with the
  current build, and checks the schema upgrades in place without losing the
  existing project or its command. A second test checks that a database
  schema newer than the running build understands is rejected instead of
  silently misread.
- CI: a `realtools` job on Linux, Windows and macOS installs Trivy, Grype,
  OSV-Scanner and golangci-lint with `go install` and runs them against small
  fixture projects, so the security and lint parsers are checked against
  real tool output, not only sample JSON, on all three platforms.

### Changed

- **API cleanup.** The `/test-command`, `/test-runs` and `/test-runs/latest`
  routes kept since v0.2.0 for compatibility are removed. Use
  `/api/projects/{id}/commands/test`, `/api/projects/{id}/runs/test` and
  `/api/projects/{id}/runs/test/latest`, which have done the same thing since
  v0.6.5.
- **No `/api/v1` prefix.** Heph is a local, single-user tool with one client
  (its own UI), so a version prefix would add indirection without a second
  consumer to protect. Before 1.0.0, a breaking change to a route or response
  shape is called out under "Changed" here and bumps the minor version;
  nothing is kept for compatibility across minor versions pre-1.0 beyond
  what's documented in the README.

### Upgrade notes

- Anything still calling the removed `/test-command`, `/test-runs` or
  `/test-runs/latest` routes gets `404` now; switch to the `/commands/test`
  and `/runs/test` routes.
- The database upgrade itself needs no action: opening an existing database
  with this build applies any migrations it is missing, as always.

## [0.7.0] - 2026-12-07

### Added

- **More scanners, no single-vendor dependency.** The Security panel now also
  suggests Grype (`grype dir:. -o json`) and OSV-Scanner
  (`osv-scanner scan source -r --format json .`) next to Trivy. The output
  format (Trivy, Grype or OSV JSON) is detected automatically, so any of them
  can be typed into the command field. Findings from all three are shown the
  same way.
- The Docker page has a **scanner** choice (Trivy or Grype). Grype scans
  images only; Dockerfile misconfiguration checks stay with Trivy.
- **Background runs with Stop.** Test, lint and security runs no longer block
  the request. The panel shows elapsed time and a **Stop** button, and keeps
  following the run if the page is reloaded. A stopped run is saved with the
  status `stopped`. Runs still in progress when Heph shuts down are saved as
  stopped.
- **Run history.** The last 20 runs per kind are listed under each panel;
  selecting one shows its full output. Stress tests keep a history as well,
  with per-run metrics and charts.
- API: `GET /api/projects/{id}/runs/{kind}` (history),
  `GET /api/projects/{id}/runs/{kind}/{runId}`,
  `GET /api/projects/{id}/runs/{kind}/status`,
  `POST /api/projects/{id}/runs/{kind}/stop`,
  `GET /api/projects/{id}/stress/runs`,
  `GET /api/projects/{id}/stress/runs/{runId}`.

  stopped Docker run removes its container.

### Changed

- `POST /api/projects/{id}/runs/{kind}` (and the older
  `POST /api/projects/{id}/test-runs`) now returns `202 Accepted` with
  `{running, startedAt, command}` instead of waiting for the result. Poll
  `.../status`, then read `.../latest`. Starting a run of a kind that is
  already running returns `409`.
- Run status `stopped` is new, alongside `passed`, `failed`, `error` and
  `timed_out`.

### Unverified against real tools

- The Grype and OSV-Scanner parsers follow the documented JSON schemas and are
  tested with sample output, not with the tools themselves. The OSV-Scanner
  command line (`scan source`) follows its v2 documentation.

## [0.6.5] - 2026-12-07

### Added

- **Docker page** (sidebar → Docker), separate from the project workspace, with
  all Docker findings in one list sorted by severity and counts per severity.
  - **Scan project Dockerfiles** checks every Dockerfile under the registered
    projects for misconfigurations (`trivy config`) and scans the images they
    are built from (`FROM`, deduplicated, at most 30 per run) for known
    vulnerabilities (`trivy image`). Build stages, `scratch` and images given
    through build arguments are skipped.
  - **Scan other…** opens a dialog to scan one image by name (local or
    registry) or one Dockerfile or folder by absolute path.
  - Scans run in the background one after another, show progress, and can be
    stopped. The latest result per target is kept; targets can be removed.
- API: `GET /docker`, `GET /api/docker/status`, `GET /api/docker/scans`,
  `POST /api/docker/scan-projects`, `POST /api/docker/scan`,
  `POST /api/docker/stop`, `DELETE /api/docker/scans/{id}`.
- Run tests, code quality checks and security scans inside Docker: each panel
  has an optional **Docker image** field. With an image set, Heph runs
  `docker run` with the project mounted at `/work`, so the tool does not have
  to be installed on your machine. Detected tools that can run from a bare
  image (Go, golangci-lint, Cargo, Maven, Gradle, .NET, Ruff, ShellCheck,
  Trivy) get an extra "in Docker" suggestion.
- A shared `heph-cache` volume keeps tool caches (such as Trivy's
  vulnerability database) between runs. Security scans mount the project
  read-only.
- Clear errors when Docker is not installed or not running, or the image
  cannot be found. A timed-out container is removed.
- `PUT /api/projects/{id}/commands/{kind}` accepts an optional `image`.

### Upgrade notes

- The database gains three columns (one per run kind) and a `docker_scans`
  table on first start.
- The Docker page needs Trivy on the machine running Heph.

## [0.6.4] - 2026-12-01

### Added

- Security panel on the project page: scan dependencies for known
  vulnerabilities and source files for hardcoded secrets with Trivy
  (`trivy fs --scanners vuln,secret`). Findings are listed most severe first
  with package, installed and fixed version, CVE link and lockfile; secrets
  with file and line. Counts by severity: critical, high, medium, low.
- Secret values are never stored; only the rule, file and line.
- Native audit tools suggested as alternatives (raw output only):
  govulncheck, npm/Yarn/pnpm audit, pip-audit, cargo audit, composer audit,
  bundler-audit and `dotnet list package --vulnerable`.
- `security` run kind for the generic API (`/commands/security`,
  `/runs/security`, `/runs/security/latest`).

## [0.4.0] - 2026-11-30

### Added

- Stress testing panel on the project page: send GET requests to a local URL
  with a number of virtual users (default 10, max 100) for a duration
  (default 30 s, 5–300 s). Shows total requests, requests per second, average
  response time, P95 latency and failed requests, with per-second charts for
  throughput and latency. Running tests update live and can be stopped.
- Built-in Go load generator; no external tool is required.
- Limits: only loopback and private network targets, one test at a time,
  10 s request timeout, response bodies read up to 1 MB, redirects and proxies
  not followed. The last 20 results per project are stored.
- API: `POST /api/projects/{id}/stress`, `POST /api/projects/{id}/stress/stop`,
  `GET /api/projects/{id}/stress`.

## [0.3.0] - 2026-11-30

### Added

- Code quality panel on the project page: run the project's linter with one
  click and see every issue with file, line, column, severity and rule above
  the raw output. Results are stored like test runs (last 20 per project).
- Lint command detection from project root files: golangci-lint and go vet,
  ESLint or the `lint` script (npm/Yarn/pnpm/Bun), Ruff, Clippy, Checkstyle
  and PMD (Maven/Gradle), dotnet format, PHPStan, RuboCop and ShellCheck.
- Lint output parsing for `file:line:col` output, ESLint "stylish", MSBuild
  and Maven formats. Only files that exist in the project count as issues;
  no report files are written into the project.
- Generic run API: `PUT /api/projects/{id}/commands/{kind}`,
  `POST /api/projects/{id}/runs/{kind}` and
  `GET /api/projects/{id}/runs/{kind}/latest` for `test` and `lint`.

### Changed

- The test and code quality panels share one implementation. The v0.2.0
  test endpoints still work.

## [0.2.0] - 2026-11-29

### Added

- Language statistics on the project page: a GitHub-style stacked bar and
  legend with each language's percentage and size, based on bytes of
  recognized source files. 22 languages plus Dockerfile and Makefile, with
  centralized extension, filename and color mappings.
- Safe directory scanner: skips excluded directories (`.git`,
  `node_modules`, `vendor`, `target`, `dist`, `build`, `.venv`, `venv`,
  `__pycache__`, `.idea`, `.vscode`), symbolic links, binary files and
  unreadable entries; reads at most 8 KB per file.
- Background language analysis on registration, manual rescan, loading
  state, and analysis of existing projects on first startup. Interrupted
  analyses are marked failed on the next start.
- Test runs: a per-project test command executed without a shell, with
  captured stdout and stderr, exit code, duration and status (passed,
  failed, timed out, error). 10-minute timeout, 1 MB output cap per stream,
  one run per project at a time.
- Terminal-style results console on the project page.
- Test command detection from project root files: Maven, Gradle (wrappers
  preferred), Go, Cargo, .NET, npm/Yarn/pnpm/Bun, Deno, pytest, unittest,
  Composer/PHPUnit, RSpec/Rake, Swift, Dart/Flutter, Mix, CTest and Make.
  Running with an empty command field uses the detected command.
- Test summaries for Maven and Gradle from JUnit XML reports: counts and a
  list of every test (passed, failed with message, skipped). Only reports
  written by the current run are used.
- API endpoints: `GET /api/projects/{id}/languages`,
  `POST /api/projects/{id}/languages/scan`,
  `PUT /api/projects/{id}/test-command`, `POST /api/projects/{id}/test-runs`,
  `GET /api/projects/{id}/test-runs/latest`.
- Database migrations for language analysis, language statistics, test
  commands and command run history (last 20 runs per project).

### Changed

- Removed the hint below the project details panel; the removal
  confirmation dialog still states that files are not touched.

### Security

- Test runs execute commands on the local machine with Heph's permissions.
  Heph has no authentication, so anyone who can reach its address can run
  commands. Keep the default `127.0.0.1` binding.

### Upgrade notes

- The database is migrated automatically on first start. Existing projects
  are analyzed for language statistics once, in the background.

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

[Unreleased]: https://github.com/Ssajaia/Hephaestus/compare/v0.8.0...HEAD
[0.8.0]: https://github.com/Ssajaia/Hephaestus/compare/v0.7.0...v0.8.0
[0.7.0]: https://github.com/Ssajaia/Hephaestus/compare/v0.6.5...v0.7.0
[0.6.5]: https://github.com/Ssajaia/Hephaestus/compare/v0.6.4...v0.6.5
[0.6.4]: https://github.com/Ssajaia/Hephaestus/compare/v0.4.0...v0.6.4
[0.4.0]: https://github.com/Ssajaia/Hephaestus/compare/v0.3.0...v0.4.0
[0.3.0]: https://github.com/Ssajaia/Hephaestus/compare/v0.2.0...v0.3.0
[0.2.0]: https://github.com/Ssajaia/Hephaestus/compare/v0.1.0...v0.2.0
[0.1.0]: https://github.com/Ssajaia/Hephaestus/releases/tag/v0.1.0
