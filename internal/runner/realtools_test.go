//go:build realtools

// This file only runs in the "realtools" CI job (go test -tags realtools),
// which installs trivy, grype, golangci-lint and osv-scanner with `go install`
// before the test step. It checks that Heph's parsers understand the actual
// output of these tools, not just the sample JSON used by the rest of the
// package's tests. Run locally with the tools on PATH:
//
//	go test -tags realtools ./internal/runner/...
package runner

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// vulnerableModule is a tiny Go module with one known-vulnerable dependency,
// so every scanner below has something real to find.
func vulnerableModule(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "go.mod"), "module realtools-fixture\n\ngo 1.21\n\nrequire golang.org/x/text v0.3.7\n")
	writeFile(t, filepath.Join(dir, "main.go"), "package main\n\nimport _ \"golang.org/x/text/language\"\n\nfunc main() {}\n")
	cmd := exec.Command("go", "mod", "tidy")
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go mod tidy: %v\n%s", err, out)
	}
	return dir
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func requireTool(t *testing.T, name string) {
	t.Helper()
	if _, err := exec.LookPath(name); err != nil {
		t.Skipf("%s not on PATH", name)
	}
}

func runTool(t *testing.T, dir string, timeout time.Duration, args ...string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	res, err := Run(ctx, Spec{Dir: dir, Args: args, MaxOutput: securityMaxOutput, Timeout: timeout})
	if err != nil {
		t.Fatalf("run %v: %v", args, err)
	}
	if strings.TrimSpace(res.Stdout) == "" {
		t.Fatalf("run %v produced no output; stderr: %s", args, res.Stderr)
	}
	return res.Stdout
}

func TestRealTrivy(t *testing.T) {
	requireTool(t, "trivy")
	dir := vulnerableModule(t)
	out := runTool(t, dir, 3*time.Minute, "trivy", "fs", "--scanners", "vuln", "--format", "json", "--quiet", ".")
	sum := ParseSecurityOutput(out, dir)
	if sum == nil {
		t.Fatal("trivy output not recognized")
	}
	t.Logf("trivy: %d findings", sum.Total())
}

func TestRealGrype(t *testing.T) {
	requireTool(t, "grype")
	dir := vulnerableModule(t)
	out := runTool(t, dir, 3*time.Minute, "grype", "dir:.", "-o", "json")
	sum := ParseSecurityOutput(out, dir)
	if sum == nil {
		t.Fatal("grype output not recognized")
	}
	t.Logf("grype: %d findings", sum.Total())
}

func TestRealOSVScanner(t *testing.T) {
	requireTool(t, "osv-scanner")
	dir := vulnerableModule(t)
	// osv-scanner exits 1 when it finds vulnerabilities; that is expected here.
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	res, err := Run(ctx, Spec{Dir: dir, Args: []string{"osv-scanner", "scan", "source", "-r", "--format", "json", "."}, MaxOutput: securityMaxOutput, Timeout: 3 * time.Minute})
	if err != nil {
		t.Fatalf("run osv-scanner: %v", err)
	}
	if strings.TrimSpace(res.Stdout) == "" {
		t.Fatalf("osv-scanner produced no output; stderr: %s", res.Stderr)
	}
	sum := ParseSecurityOutput(res.Stdout, dir)
	if sum == nil {
		t.Fatal("osv-scanner output not recognized")
	}
	t.Logf("osv-scanner: %d findings", sum.Total())
}

func TestRealGolangciLint(t *testing.T) {
	requireTool(t, "golangci-lint")
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "go.mod"), "module realtools-lint-fixture\n\ngo 1.21\n")
	// x compiles fine (it's used below) but the assignment of 1 is
	// overwritten before it's read, which ineffassign (a default linter)
	// flags without the file failing to build.
	writeFile(t, filepath.Join(dir, "main.go"), "package main\n\nimport \"fmt\"\n\nfunc main() {\n\tx := 1\n\tx = 2\n\tfmt.Println(x)\n}\n")
	out := runTool(t, dir, 2*time.Minute, "golangci-lint", "run")
	if !strings.Contains(out, "ineffassign") {
		t.Fatalf("expected golangci-lint to flag the ineffectual assignment; got: %s", out)
	}
}
