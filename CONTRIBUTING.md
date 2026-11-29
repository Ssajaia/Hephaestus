# Contributing to Heph

## Setup

Requirements: Go 1.24 or newer. No C compiler is needed.

```sh
git clone https://github.com/Ssajaia/Hephaestus.git
cd Hephaestus
go mod tidy
go build -o heph ./cmd/heph
./heph -db ./dev.db    # use a separate database while developing
```

## Before opening a pull request

Run the same checks as CI:

```sh
gofmt -l .        # must print nothing; fix with: gofmt -w .
go vet ./...
go test ./...
```

- Add or update tests for every change. Tests must use temporary directories
  (`t.TempDir()`) and isolated databases, never real user directories or
  network services.
- Keep dependencies minimal. Discuss a new dependency in an issue first.
- Frontend changes stay in plain HTML templates, CSS and vanilla JavaScript.
  No frameworks or build steps.
- Database changes are new entries appended to `migrations` in
  `internal/database/database.go`. Never edit an existing migration.
- New languages go in `internal/languages/languages.go`; new test command
  detections go in `Detect` in `internal/runner/detect.go`, each with a test
  case in `detect_test.go`.

## Commit messages

Use [Conventional Commits](https://www.conventionalcommits.org/):

```
feat(runner): detect Swift packages
fix(server): return 404 for unknown project
docs: explain CTest requirements
refactor(runner): merge report parsing into detect.go
test(database): cover run pruning
chore: update CI workflow
```

Keep each commit focused on one change.

## Changelog

Add user-visible changes under `## [Unreleased]` in `CHANGELOG.md`, in the
matching section (`Added`, `Changed`, `Fixed`, `Removed`, `Security`).
