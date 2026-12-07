# Heph

[![CI](https://github.com/Ssajaia/Hephaestus/actions/workflows/ci.yml/badge.svg)](https://github.com/Ssajaia/Hephaestus/actions/workflows/ci.yml)
![Go](https://img.shields.io/badge/go-1.24+-00ADD8)
[![Release](https://img.shields.io/github/v/release/Ssajaia/Hephaestus?include_prereleases&sort=semver)](https://github.com/Ssajaia/Hephaestus/releases)

Heph is a self-hosted, local software quality and testing platform. Register existing project directories, see their language breakdown, and run their test suites from a web interface. Everything runs on your machine and is stored in SQLite.

![Heph project page with language statistics and a test run](docs/screenshot.png)

## Quick start

```sh
git clone https://github.com/Ssajaia/Hephaestus.git && cd Hephaestus
go mod tidy && go build -o heph ./cmd/heph
./heph
```

Open http://127.0.0.1:8080, add a project directory, and click **Run tests**.

## Contents

- [Features](#features)
- [Requirements](#requirements)
- [Install](#install) · [Build](#build) · [Run](#run)
- [Usage](#usage)
- [REST API](#rest-api)
- [Test](#test)
- [Project layout](#project-layout)
- [Troubleshooting](#troubleshooting)
- [Roadmap](#roadmap)
- [Security notes](#security-notes)
- [Contributing](#contributing)

## Features

- **Projects** — register local directories by absolute path; Heph never modifies them.
- **Language statistics** — GitHub-style language bar and legend, computed from the bytes of recognized source files. Runs automatically on registration, with a manual rescan.
- **Test runs** — run a project's tests with one click and see the result in a terminal-style console: status, exit code, duration, stdout and stderr.
- **Build tool detection** — Heph suggests the test command from the project's build files (Maven, Gradle, Go, Cargo, npm, pytest and more), so most projects need no configuration.
- **Test summaries** — for Maven and Gradle, every test is listed as passed, failed or skipped, read from the JUnit XML reports they write.
- **Code quality** — run the project's linter (golangci-lint, ESLint, Ruff, Clippy, Checkstyle, PHPStan, RuboCop, ShellCheck, ...) with one click and see every issue with its file, line, severity and rule.
- **Security** — scan dependencies for known vulnerabilities and code for hardcoded secrets with [Trivy](https://trivy.dev); findings listed by severity with CVE, package and fixed version.
- **Docker mode** — run any of the three command panels inside a Docker image instead of on your machine, so the linter or scanner needs no local install.
- **Runs and history** — test, lint and security runs go to the background with a **Stop** button; the last 20 runs per kind (and stress tests) stay available.
- **Docker page** — scan every Dockerfile in your projects, the images they are built from, or any image or Dockerfile you name, for misconfigurations and vulnerabilities, sorted by severity.
- **Stress testing** — load a local URL with up to 100 virtual users and see requests per second, average and P95 latency, failure rate and per-second charts. Built in; nothing to install.

## Requirements

- Go 1.24+

To run a project's tests, its own toolchain must be installed and on `PATH` (for example a JDK and Maven for a Maven project). Heph does not install toolchains.

No C compiler is needed. Heph uses [`modernc.org/sqlite`](https://pkg.go.dev/modernc.org/sqlite), a pure-Go SQLite implementation, so it builds with `CGO_ENABLED=0` on Linux, macOS and Windows. The resulting `heph` executable is self-contained: templates, CSS, JS and SQLite are all built in, with no runtime dependencies.

## Install

```sh
git clone https://github.com/Ssajaia/Hephaestus.git
cd Hephaestus
go mod tidy   # first time only: downloads dependencies and writes go.sum
```

Or install the binary directly:

```sh
go install github.com/ssajaia/hephaestus/cmd/heph@latest
```

## Build

```sh
go build -o heph ./cmd/heph        # Linux / macOS
go build -o heph.exe ./cmd/heph    # Windows
```

## Run

```sh
./heph
# Heph is running url=http://127.0.0.1:8080
```

Open http://127.0.0.1:8080. Stop with Ctrl+C (graceful shutdown).

### Configuration

| Flag    | Env var     | Default                          |
| ------- | ----------- | -------------------------------- |
| `-host` | `HEPH_HOST` | `127.0.0.1`                      |
| `-port` | `HEPH_PORT` | `8080`                           |
| `-db`   | `HEPH_DB`   | `<user config dir>/heph/heph.db` |

Flags override environment variables. The user config dir is `~/.config` on Linux, `~/Library/Application Support` on macOS, `%AppData%` on Windows. The database and its directory are created automatically.

`heph -version` prints the build version and exits (a release binary reports its tag, e.g. `heph v0.8.0`; a plain `go build` reports `heph dev`).

## Usage

1. **Projects → Add project**, enter an absolute directory path, **Register**.
2. The project appears on the dashboard and project list; click it for details.
3. The **Languages** section fills in automatically. Use **Rescan** after changing the project.
4. In **Tests**, click **Run tests**. If Heph detected a build tool, leaving the command field empty uses the detected command; otherwise type the command, e.g. `go test ./...`. The page shows the result when the command finishes.
5. In **Code quality**, click **Run checks** to run the detected linter (or type your own command). Issues are listed by file and line above the raw output.
6. In **Security**, click **Run scan** to run Trivy (install it first). Vulnerable packages and found secrets are listed most severe first. The first scan downloads Trivy's vulnerability database and needs internet.
7. Open **Docker** in the sidebar and click **Scan project Dockerfiles**, or **Scan other…** to scan one image or Dockerfile. See [Docker page](#docker-page).
8. In **Stress testing**, start your app, enter its URL (e.g. `http://localhost:8080/`), set virtual users and duration and click **Start test**. Results update every second; **Stop** ends the test early. Only localhost and private network addresses are accepted.
9. **Remove registration** on the details page deletes the record from Heph only. The directory is never modified.

### Language detection

Recognized languages: Go, Rust, Java, Kotlin, JavaScript, TypeScript, Python, C, C++, C#, PHP, Ruby, Swift, Dart, HTML, CSS, SCSS, Shell, PowerShell, SQL, Lua, Markdown, Dockerfile, Makefile. Mappings live in `internal/languages/languages.go`.

Excluded directories: `.git`, `node_modules`, `vendor`, `target`, `dist`, `build`, `.venv`, `venv`, `__pycache__`, `.idea`, `.vscode`. Symbolic links and binary files are skipped.

### Test command detection

Heph checks the project root only and detects build tools, not test frameworks — the build tool runs whichever framework the project uses (JUnit, TestNG, Jest, RSpec, ...).

| Found in project root                                                                       | Suggested command                                                                                      |
| ------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------ |
| `mvnw` / `mvnw.cmd`, else `pom.xml`                                                         | `./mvnw -B test`, else `mvn -B test`                                                                   |
| `gradlew` / `gradlew.bat`, else `build.gradle(.kts)` / `settings.gradle(.kts)`              | `./gradlew test --console=plain`, else `gradle test --console=plain`                                   |
| `go.mod`                                                                                    | `go test -v ./...`                                                                                     |
| `Cargo.toml`                                                                                | `cargo test`                                                                                           |
| `*.sln`, `*.csproj`, `*.fsproj`                                                             | `dotnet test --logger "console;verbosity=normal"`                                                      |
| `package.json` with a `test` script                                                         | `npm test`, or `yarn test` / `pnpm test` / `bun run test` when that lockfile exists                    |
| `deno.json(c)`                                                                              | `deno test`                                                                                            |
| `pytest.ini`, `conftest.py`, or pytest config in `pyproject.toml` / `setup.cfg` / `tox.ini` | `python3 -m pytest -v`                                                                                 |
| Python project with a `tests/` or `test/` folder (no pytest config)                         | `python3 -m unittest discover -v -s tests`                                                             |
| `composer.json` with a `test` script, else `phpunit.xml(.dist)`                             | `composer test`, else `vendor/bin/phpunit` or `phpunit`                                                |
| `.rspec`, else `Rakefile`                                                                   | `rspec --format documentation`, else `rake test` (prefixed with `bundle exec` when a `Gemfile` exists) |
| `Package.swift`                                                                             | `swift test`                                                                                           |
| `pubspec.yaml`                                                                              | `flutter test` for Flutter projects, else `dart test`                                                  |
| `mix.exs`                                                                                   | `mix test --trace`                                                                                     |
| `CMakeLists.txt`                                                                            | `ctest --test-dir build --output-on-failure` (project must already be built in `build/`)               |
| `Makefile` with a `test` target                                                             | `make test`                                                                                            |

On Windows, wrappers use their `.cmd` / `.bat` variants and Python uses `python`. When several tools are found, each appears as a chip that fills in its command.

Commands run in the project directory **without a shell**: pipes, `&&`, redirects and environment variables are not interpreted. Quotes group arguments with spaces. A run is stopped after 10 minutes, and output is capped at 1 MB per stream.

After a run, Heph reads JUnit XML reports created or changed by that run from `target/surefire-reports/` and `build/test-results/*/` (root and first-level modules) to list every test.

### Lint command detection

Like tests, Heph checks the project root and suggests the project's own linters. Each linter must be installed. Commands use the linter's one-issue-per-line format, so Heph can list the issues without writing report files into the project.

| Found in project root                                                                       | Suggested command                                                     |
| ------------------------------------------------------------------------------------------- | --------------------------------------------------------------------- |
| `go.mod`                                                                                    | `golangci-lint run`, and `go vet ./...`                               |
| `package.json` with a `lint` script                                                         | `npm run lint` (or `yarn` / `pnpm` / `bun run lint` by lockfile)      |
| ESLint config (`eslint.config.*`, `.eslintrc*`)                                             | `npx eslint .`                                                        |
| Python project (`pyproject.toml`, `setup.py`, `setup.cfg`, `requirements.txt`, `ruff.toml`) | `ruff check . --output-format=concise`                                |
| `Cargo.toml`                                                                                | `cargo clippy --message-format=short`                                 |
| `pom.xml` with Checkstyle / PMD plugin                                                      | `mvn -B checkstyle:check` / `mvn -B pmd:check` (wrapper preferred)    |
| `build.gradle(.kts)` using Checkstyle or PMD                                                | `gradle check -x test --console=plain` (wrapper preferred)            |
| `*.sln`, `*.csproj`, `*.fsproj`                                                             | `dotnet format --verify-no-changes`                                   |
| `phpstan.neon(.dist)`                                                                       | `vendor/bin/phpstan analyse --error-format=raw --no-progress`         |
| `.rubocop.yml` or `Gemfile`                                                                 | `rubocop --format emacs` (with `bundle exec` when a `Gemfile` exists) |
| `*.sh` in the root or `scripts/`                                                            | `shellcheck -f gcc <scripts>`                                         |

Recognized output shapes: `file:line:col: message` (go vet, golangci-lint, Ruff, Clippy, ShellCheck, RuboCop, PHPStan), ESLint's default "stylish" output, MSBuild `file(line,col): warning CODE: message` (dotnet), and Maven `[WARN] file:[line,col] message` (Checkstyle). Only lines pointing to files that exist in the project are counted as issues. Other linters still work; their output appears in the console without the issue list.

### Security scan detection

Trivy is suggested first, followed by Grype and OSV-Scanner. Heph detects which format the output has (Trivy, Grype or OSV JSON), so any of them can be used. Grype and OSV-Scanner have their own databases, so you are not tied to one vendor. Trivy: it reads the lockfiles of Go, npm/Yarn/pnpm, Python, Rust, Java (Maven/Gradle), .NET, PHP and Ruby projects and also finds secrets in source files. The command uses `--exit-code 1`, so a scan with findings shows **FINDINGS**, and JSON output, so Heph can list them. The native audit tools below are suggested as alternatives; their output is shown as-is, without a findings list.

| Found in project root                                       | Alternative command                                     |
| ----------------------------------------------------------- | ------------------------------------------------------- |
| `go.mod`                                                    | `govulncheck ./...`                                     |
| `pnpm-lock.yaml` / `yarn.lock` / `package.json`             | `pnpm audit` / `yarn audit` / `npm audit`               |
| `pyproject.toml`, `requirements.txt`, `setup.py`, `Pipfile` | `pip-audit`                                             |
| `Cargo.toml`                                                | `cargo audit`                                           |
| `composer.json`                                             | `composer audit`                                        |
| `Gemfile.lock`                                              | `bundle audit check`                                    |
| `*.sln`, `*.csproj`, `*.fsproj`                             | `dotnet list package --vulnerable --include-transitive` |

### Docker mode

Set **Docker image** in a panel (or click a _… in Docker_ chip) and Heph runs

```
docker run --rm --init --mount <project>:/work --mount heph-cache:/root/.cache -w /work --entrypoint "" <image> <command>
```

The command is the same as without Docker; the image's own entrypoint is cleared, so `golangci-lint run` runs exactly as written. Leave the field empty to run on your machine.

- Docker must be installed and running. The first run pulls the image, which can take a while.
- The project is mounted read-write, so test reports and build output appear in your project as usual. Security scans mount it read-only.
- `heph-cache` keeps tool caches between runs, so Trivy downloads its database once.
- Paths in the output are mapped back to project files, so the issue list works as before.
- Suggestions exist only for tools a bare image can run. Tools that need your project's installed dependencies (npm, pytest, PHPStan, ...) have none; a bare image cannot see your `node_modules` or virtualenv.
- On Linux, files a container creates in your project are owned by the image's user (usually root). Docker Desktop on Windows and macOS does not do this.
- Project paths containing a comma cannot be mounted.

### Docker page

The **Docker** page scans Docker artifacts with [Trivy](https://trivy.dev), which must be installed on the machine running Heph. It is separate from the project pages and lists everything in one table sorted by severity.

- **Scan project Dockerfiles** looks for Dockerfiles (`Dockerfile`, `Dockerfile.*`, `*.dockerfile`, `Containerfile`) in every registered project. It checks them for misconfigurations (for example running as root) with `trivy config`, then scans each distinct base image from their `FROM` lines with `trivy image`. Build stages, `scratch` and images given through build arguments (`FROM $BASE`) cannot be resolved without building and are skipped. At most 30 images are scanned per run.
- **Scan other…** scans one image by name (a local image from your Docker or a registry image), or one Dockerfile or a folder by absolute path.
- Scans run one after another in the background. The first one downloads Trivy's vulnerability database; each registry image is downloaded by Trivy (layers, not run). **Stop** cancels the current scan. The scanner choice (Trivy or Grype) applies to images; Grype does not check Dockerfiles.
- The latest result per target is stored; scanning a target again replaces it. **Remove** deletes a result from Heph only.
- Heph never builds or runs images or Dockerfiles.

## REST API

All endpoints are unversioned (`/api/...`, no `/api/v1`): Heph is a local
single-user tool with one client (its own UI), so a version prefix would add
indirection without a second consumer to protect. Before 1.0.0, a breaking
change to a response shape or a route is called out under "Changed" in the
changelog and bumps the minor version; nothing is kept for compatibility
across minor versions pre-1.0 except what is documented here.

| Method | Path                                     | Description                                                                                           |
| ------ | ---------------------------------------- | ----------------------------------------------------------------------------------------------------- |
| GET    | `/api/health`                            | Liveness check                                                                                        |
| GET    | `/api/projects`                          | List projects                                                                                         |
| POST   | `/api/projects`                          | Register `{"path": "/abs/dir"}` → 201 / 400 / 409                                                     |
| GET    | `/api/projects/{id}`                     | Get one project → 200 / 404                                                                           |
| DELETE | `/api/projects/{id}`                     | Remove registration → 204 / 404                                                                       |
| GET    | `/api/projects/{id}/languages`           | Language statistics and analysis status                                                               |
| POST   | `/api/projects/{id}/languages/scan`      | Start a rescan in the background → 202                                                                |
| PUT    | `/api/projects/{id}/commands/{kind}`     | Save the command (and optionally `image`) for `test`, `lint` or `security`; empty clears it           |
| POST   | `/api/projects/{id}/runs/{kind}`         | Start a `test`, `lint` or `security` run in the background → 202 / 400 / 404 / 409                    |
| GET    | `/api/projects/{id}/runs/{kind}`         | History, newest first (last 20, without output) → 200                                                 |
| GET    | `/api/projects/{id}/runs/{kind}/latest`  | Most recent run of that kind → 200 / 404                                                              |
| GET    | `/api/projects/{id}/runs/{kind}/status`  | `{running, startedAt, command}` → 200                                                                 |
| POST   | `/api/projects/{id}/runs/{kind}/stop`    | Stop the running run; it is saved as `stopped` → 200 / 409                                            |
| GET    | `/api/projects/{id}/runs/{kind}/{runId}` | One stored run with its output → 200 / 404                                                            |
| GET    | `/api/projects/{id}/stress/runs`         | Stress test history → 200                                                                             |
| GET    | `/api/projects/{id}/stress/runs/{runId}` | One stress test with its series → 200 / 404                                                           |
| GET    | `/api/docker/scans`                      | Latest result per scanned Docker target                                                               |
| GET    | `/api/docker/status`                     | Progress of the running Docker scan                                                                   |
| POST   | `/api/docker/scan-projects`              | Scan Dockerfiles and base images of all projects → 202 / 400 / 409                                    |
| POST   | `/api/docker/scan`                       | Scan one target `{"kind": "image" or "dockerfile", "target": "..."}` → 202 / 400 / 409                |
| POST   | `/api/docker/stop`                       | Stop the running Docker scan → 204 / 409                                                              |
| DELETE | `/api/docker/scans/{id}`                 | Remove a stored result → 204 / 404                                                                    |
| POST   | `/api/projects/{id}/stress`              | Start a stress test `{"url": "http://localhost:8080/", "vus": 10, "durationS": 30}` → 202 / 400 / 409 |
| POST   | `/api/projects/{id}/stress/stop`         | Stop the running stress test → 204 / 409                                                              |
| GET    | `/api/projects/{id}/stress`              | Running test with live results, or the latest stored one → 200 / 404                                  |

Errors are returned as `{"error": "message"}`.

## Test

```sh
go test ./...
```

Tests use temporary directories and isolated databases only.

## Project layout

```
cmd/heph             entry point: config, DB, analyzer, server, signal handling
internal/config      flags + environment
internal/database    SQLite open, migrations (PRAGMA user_version), queries
internal/projects    path validation and registration service
internal/languages   language definitions, directory scanner, background analyzer
internal/runner      command execution, test/lint/security detection, report, lint and Trivy output parsing
internal/stress      HTTP load generator and stress test manager
internal/dockerscan  Dockerfile and image scanning with Trivy
internal/server      routing, middleware, API and page handlers
web/                 embedded templates/ and static/
```

## Troubleshooting

| Problem                                              | Fix                                                                                                                                                        |
| ---------------------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `listen on 127.0.0.1:8080: address already in use`   | Another program uses the port. Start with `-port 9090`.                                                                                                    |
| Console shows `command "mvn" not found` (or similar) | The tool isn't installed or isn't on `PATH` for the user running Heph. Install it, or enter the full path to the executable.                               |
| `npm test` fails with missing modules                | Dependencies aren't installed. Run `npm install` in the project first. The same applies to `bundle install`, `composer install`, `pip install` and others. |
| Gradle run shows output but no test list             | Gradle skipped tests because nothing changed, so no new report was written. Add `--rerun-tasks` to the command.                                            |
| CTest reports no tests                               | The project must be configured and built in `build/` first, e.g. `cmake -B build && cmake --build build`.                                                  |
| Command with `&&`, `\|` or `VAR=value` doesn't work  | Commands run without a shell. Call a shell explicitly: `sh -c "npm ci && npm test"` or `cmd /c "npm ci && npm test"`.                                      |
| Windows: `python3` not found                         | Heph suggests `python` on Windows. If you saved `python3`, clear the field or change it.                                                                   |
| Code quality shows output but no issue list          | The linter's output format isn't recognized, or it reported paths outside the project. Use the suggested command (it selects a supported format).          |
| Security scan fails on first run                     | Trivy downloads its vulnerability database (tens of MB) on first use and needs internet. Run `trivy fs .` once in a terminal to see the error.             |
| Security shows output but no findings list           | Only Trivy, Grype and OSV-Scanner JSON output is parsed. Keep JSON output in the command; other audit tools show raw output.                               |
| Docker page: "Trivy is not installed"                | Install Trivy and make sure `trivy` works in a terminal, then restart Heph so it sees the new PATH.                                                        |
| Docker page: an image shows an error                 | Trivy could not read the image. Check the name and tag, that you are online for registry images, and that the Docker daemon is running for local ones.     |
| "Docker is not running"                              | Start Docker Desktop or the Docker service, then run again.                                                                                                |
| "Docker could not find that image"                   | Check the image name and tag, and that you are online for the first pull.                                                                                  |
| `golangci-lint` not found                            | Install it, or use the **go vet** chip, which needs only Go.                                                                                               |
| Run stops after 10 minutes with TIMED OUT            | Runs are limited to 10 minutes. Run a smaller test selection.                                                                                              |
| Project shows a **missing** badge                    | The registered directory was moved, renamed or deleted. Remove the registration and add the new path.                                                      |

## Roadmap

Planned, roughly in order:

- Test status on the dashboard and project list, with a run history per project
- Build action next to tests and lint, using the same console
- Structured results for Go (`go test -json`), like the Maven/Gradle test list

## Security notes

- Binds to `127.0.0.1` by default. There is no authentication; binding to another interface logs a warning and exposes the API to anyone who can reach it.
- When bound to loopback, requests with a non-local `Host` header are rejected (DNS-rebinding protection). State-changing requests with a foreign `Origin` are rejected, and `POST` requires `application/json` (CSRF protection).
- Path validation and language scanning only read files. Heph itself never writes to, or deletes from, registered directories. Test commands you run can, like running them in a terminal (for example Maven writes `target/`).
- **Test runs execute commands on your machine** with Heph's permissions. Anyone who can reach Heph's address can run commands, so keep it bound to `127.0.0.1`.
- Paths are canonicalised (cleaned, symlinks resolved) so the same directory cannot be registered twice under different spellings.

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md). To report a security problem, see [SECURITY.md](SECURITY.md).
