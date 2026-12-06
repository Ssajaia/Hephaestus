#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")"
go mod tidy
go build -o heph ./cmd/heph
if command -v docker >/dev/null && docker info >/dev/null 2>&1; then
  for img in golang:1 golangci/golangci-lint:latest aquasec/trivy:latest; do docker pull "$img"; done
else
  echo "Docker not available; skipping image pulls" >&2
fi
(sleep 1; xdg-open http://127.0.0.1:8080 2>/dev/null || open http://127.0.0.1:8080 2>/dev/null) &
exec ./heph
