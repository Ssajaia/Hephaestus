$ErrorActionPreference = "Stop"
Set-Location $PSScriptRoot

go mod tidy;                    if ($LASTEXITCODE) { throw "go mod tidy failed" }
go build -o heph.exe ./cmd/heph; if ($LASTEXITCODE) { throw "go build failed" }

if (Get-Command docker -ErrorAction SilentlyContinue) {
    docker info *> $null
    if ($LASTEXITCODE -eq 0) {
        foreach ($img in "golang:1", "golangci/golangci-lint:latest", "aquasec/trivy:latest") {
            docker pull $img
        }
    } else { Write-Warning "Docker is not running; skipping image pulls." }
} else { Write-Warning "Docker not found; skipping image pulls." }

Start-Job { Start-Sleep 1; Start-Process "http://127.0.0.1:8080" } | Out-Null
.\heph.exe
