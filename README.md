# Heph

Heph is a self-hosted, local software quality and testing platform. This release is the foundation: a local web server, a dashboard, and registration of existing project directories backed by SQLite.

## Requirements

- Go 1.24+

No C compiler is needed. Heph uses [`modernc.org/sqlite`](https://pkg.go.dev/modernc.org/sqlite), a pure-Go SQLite implementation, so it builds with `CGO_ENABLED=0` on Linux, macOS and Windows. The resulting `heph` executable is self-contained: templates, CSS, JS and SQLite are all built in, with no runtime dependencies.

## Install

```sh
git clone https://github.com/ssajaia/hephaestus.git
cd hephaestus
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

| Flag    | Env var     | Default                              |
|---------|-------------|--------------------------------------|
| `-host` | `HEPH_HOST` | `127.0.0.1`                          |
| `-port` | `HEPH_PORT` | `8080`                               |
| `-db`   | `HEPH_DB`   | `<user config dir>/heph/heph.db`     |

Flags override environment variables. The user config dir is `~/.config` on Linux, `~/Library/Application Support` on macOS, `%AppData%` on Windows. The database and its directory are created automatically.

## Usage

1. **Projects → Add project**, enter an absolute directory path, **Register**.
2. The project appears on the dashboard and project list; click it for details.
3. **Remove registration** on the details page deletes the record from Heph only. The directory is never modified.

## REST API

| Method | Path                  | Description                                  |
|--------|-----------------------|----------------------------------------------|
| GET    | `/api/health`         | Liveness check                               |
| GET    | `/api/projects`       | List projects                                |
| POST   | `/api/projects`       | Register `{"path": "/abs/dir"}` → 201 / 400 / 409 |
| GET    | `/api/projects/{id}`  | Get one project → 200 / 404                  |
| DELETE | `/api/projects/{id}`  | Remove registration → 204 / 404              |

Errors are returned as `{"error": "message"}`.

## Test

```sh
go test ./...
```

Tests use temporary directories and isolated databases only.

## Project layout

```
cmd/heph            entry point: config, DB, server, signal handling
internal/config     flags + environment
internal/database   SQLite open, migrations (PRAGMA user_version), queries
internal/projects   path validation and registration service
internal/server     routing, middleware, API and page handlers
web/                embedded templates/ and static/
```

## Security notes

- Binds to `127.0.0.1` by default. There is no authentication; binding to another interface logs a warning and exposes the API to anyone who can reach it.
- When bound to loopback, requests with a non-local `Host` header are rejected (DNS-rebinding protection). State-changing requests with a foreign `Origin` are rejected, and `POST` requires `application/json` (CSRF protection).
- Path validation only reads metadata and lists one directory entry. Heph never writes to, or deletes from, registered directories.
- Paths are canonicalised (cleaned, symlinks resolved) so the same directory cannot be registered twice under different spellings.
