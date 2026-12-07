package dockerscan

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/ssajaia/hephaestus/internal/database"
)

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestBaseImages(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "Dockerfile"), `# syntax=docker/dockerfile:1
ARG VERSION=1.24
FROM --platform=$BUILDPLATFORM golang:1.24 AS build
FROM ${BASE}
FROM alpine:3.20 as runtime
FROM build AS test
from golang:1.24
FROM scratch
FROM ghcr.io/owner/app@sha256:abc123
COPY --from=build /x /x
FROM -bad
`)
	got := BaseImages(filepath.Join(dir, "Dockerfile"))
	want := []string{"golang:1.24", "alpine:3.20", "ghcr.io/owner/app@sha256:abc123"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("images = %v, want %v", got, want)
	}
	if BaseImages(filepath.Join(dir, "missing")) != nil {
		t.Fatal("missing file should give no images")
	}
}

func TestFindDockerfiles(t *testing.T) {
	dir := t.TempDir()
	for _, f := range []string{"Dockerfile", "api/Dockerfile.dev", "web/app.dockerfile", "node_modules/x/Dockerfile", "vendor/Dockerfile", "README.md", "docs/notes.txt"} {
		write(t, filepath.Join(dir, f), "FROM alpine\n")
	}
	got := FindDockerfiles(dir)
	want := map[string]bool{"Dockerfile": true, "api/Dockerfile.dev": true, "web/app.dockerfile": true}
	if len(got) != len(want) {
		t.Fatalf("found %v", got)
	}
	for _, f := range got {
		if !want[f] {
			t.Errorf("unexpected %q", f)
		}
	}
}

// fakeTrivy installs a stand-in trivy that answers `config` and `image`
// like the real one and logs its arguments. Image "slow" never finishes and
// image "missing" fails.
func fakeTrivy(t *testing.T) (logFile string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("uses a shell script as the trivy CLI")
	}
	dir := t.TempDir()
	logFile = filepath.Join(dir, "calls")
	script := `#!/bin/sh
echo "$@" >> '` + logFile + `'
case "$1" in
config)
  echo '{"Results":[
    {"Target":"Dockerfile","Class":"config","Type":"dockerfile","Misconfigurations":[
      {"ID":"DS002","AVDID":"AVD-DS-0002","Title":"Image user should not be root","Resolution":"Add USER","Severity":"HIGH","PrimaryURL":"https://avd.aquasec.com/misconfig/ds002","CauseMetadata":{"StartLine":7}}]},
    {"Target":"Dockerfile.dev","Class":"config","Type":"dockerfile","Misconfigurations":[
      {"ID":"DS026","Title":"No HEALTHCHECK defined","Severity":"LOW","CauseMetadata":{"StartLine":1}}]},
    {"Target":"deploy/main.tf","Class":"config","Type":"terraform","Misconfigurations":[
      {"ID":"AVD-AWS-1","Title":"terraform finding","Severity":"CRITICAL"}]}]}'
  ;;
image)
  for last; do :; done
  case "$last" in
  slow) sleep 30 ;;
  missing) echo 'FATAL unable to find the specified image "missing"' >&2; exit 1 ;;
  esac
  echo '{"Results":[{"Target":"'$last' (alpine 3.20)","Class":"os-pkgs","Vulnerabilities":[
    {"VulnerabilityID":"CVE-2024-1","PkgName":"openssl","InstalledVersion":"3.0","FixedVersion":"3.1","Severity":"CRITICAL"},
    {"VulnerabilityID":"CVE-2024-2","PkgName":"zlib","InstalledVersion":"1.2","Severity":"LOW"}]}]}'
  ;;
esac
`
	bin := filepath.Join(dir, "trivy")
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	old := trivyBin
	trivyBin = bin
	t.Cleanup(func() { trivyBin = old })
	return logFile
}

func isMissing(err error, tool string) bool {
	var mt *MissingToolError
	return errors.As(err, &mt) && mt.Tool == tool
}

func newManager(t *testing.T) (*Manager, *database.DB) {
	t.Helper()
	db, err := database.Open(filepath.Join(t.TempDir(), "heph.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	m := NewManager(db, slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(m.Close)
	return m, db
}

func waitIdle(t *testing.T, m *Manager) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for m.Status().Running {
		if time.Now().After(deadline) {
			t.Fatal("scan did not finish")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestScanProjects(t *testing.T) {
	logFile := fakeTrivy(t)
	m, db := newManager(t)
	ctx := context.Background()

	if err := m.StartProjects(ctx, ""); !errors.Is(err, ErrNothingFound) {
		t.Fatalf("no projects: %v", err)
	}
	app := t.TempDir()
	write(t, filepath.Join(app, "Dockerfile"), "FROM golang:1.24 AS build\nFROM alpine:3\n")
	write(t, filepath.Join(app, "Dockerfile.dev"), "FROM alpine:3\n")
	plain := t.TempDir()
	write(t, filepath.Join(plain, "main.go"), "package main")
	pa, _ := db.InsertProject(ctx, "app", app, time.Now())
	if _, err := db.InsertProject(ctx, "plain", plain, time.Now()); err != nil {
		t.Fatal(err)
	}

	if err := m.StartProjects(ctx, ""); err != nil {
		t.Fatal(err)
	}
	if err := m.StartProjects(ctx, ""); !errors.Is(err, ErrBusy) {
		t.Fatalf("second start: %v", err)
	}
	waitIdle(t, m)

	scans, err := m.List(ctx)
	if err != nil || len(scans) != 3 { // 1 Dockerfile target + 2 distinct images
		t.Fatalf("scans = %+v, %v", scans, err)
	}
	byTarget := map[string]database.DockerScan{}
	for _, s := range scans {
		byTarget[s.Target] = s
		if s.Status != database.DockerScanOK || s.Summary == nil || s.ProjectID == nil || *s.ProjectID != pa.ID {
			t.Fatalf("scan = %+v", s)
		}
	}
	cfg := byTarget[app].Summary
	if cfg.High != 1 || cfg.Low != 1 || cfg.Total() != 2 {
		t.Fatalf("Dockerfile counts %+v (Terraform findings must be dropped)", cfg)
	}
	if f := cfg.Findings[0]; f.Kind != database.FindingMisconfig || f.ID != "AVD-DS-0002" || f.Line != 7 || f.Detail != "Add USER" || f.Target != "Dockerfile" {
		t.Fatalf("first finding = %+v", f)
	}
	img := byTarget["alpine:3"].Summary
	if img.Critical != 1 || img.Low != 1 || img.Findings[0].Package != "openssl" {
		t.Fatalf("image summary = %+v", img)
	}
	if byTarget["golang:1.24"].Origin != "app · Dockerfile" {
		t.Fatalf("origin = %q", byTarget["golang:1.24"].Origin)
	}
	calls, _ := os.ReadFile(logFile)
	if n := strings.Count(string(calls), "image "); n != 2 {
		t.Fatalf("alpine:3 must be scanned once; calls:\n%s", calls)
	}
}

func TestScanTargets(t *testing.T) {
	fakeTrivy(t)
	m, _ := newManager(t)
	ctx := context.Background()

	for _, bad := range []struct{ kind, ref string }{
		{database.DockerKindImage, ""}, {database.DockerKindImage, "--privileged"}, {database.DockerKindImage, "a b"},
		{database.DockerKindDockerfile, "relative/Dockerfile"}, {database.DockerKindDockerfile, filepath.Join(t.TempDir(), "nope")},
		{database.DockerKindDockerfile, t.TempDir()}, {"other", "x"},
	} {
		var ie *InputError
		if err := m.StartTarget(bad.kind, bad.ref, ""); !errors.As(err, &ie) {
			t.Errorf("%v: want InputError, got %v", bad, err)
		}
	}
	notDocker := filepath.Join(t.TempDir(), "main.go")
	write(t, notDocker, "package main")
	var ie *InputError
	if err := m.StartTarget(database.DockerKindDockerfile, notDocker, ""); !errors.As(err, &ie) {
		t.Errorf("non-Dockerfile accepted: %v", err)
	}

	// A single Dockerfile keeps only its own findings.
	dir := t.TempDir()
	write(t, filepath.Join(dir, "Dockerfile.dev"), "FROM alpine\n")
	write(t, filepath.Join(dir, "Dockerfile"), "FROM alpine\n")
	if err := m.StartTarget(database.DockerKindDockerfile, filepath.Join(dir, "Dockerfile.dev"), ""); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, m)
	if err := m.StartTarget(database.DockerKindImage, "missing", ""); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, m)

	scans, _ := m.List(ctx)
	if len(scans) != 2 {
		t.Fatalf("scans = %+v", scans)
	}
	for _, s := range scans {
		switch s.Kind {
		case database.DockerKindDockerfile:
			if s.Summary == nil || s.Summary.Total() != 1 || s.Summary.Findings[0].Target != "Dockerfile.dev" || s.Origin != "manual" || s.ProjectID != nil {
				t.Fatalf("file scan = %+v", s)
			}
		case database.DockerKindImage:
			if s.Status != database.DockerScanError || s.Summary != nil || !strings.Contains(s.Error, "unable to find the specified image") {
				t.Fatalf("failed image scan = %+v", s)
			}
		}
	}
	if err := m.Delete(ctx, scans[0].ID); err != nil {
		t.Fatal(err)
	}
}

func TestStopAndMissingTrivy(t *testing.T) {
	old := trivyBin
	trivyBin = "heph-no-such-trivy"
	m, _ := newManager(t)
	if err := m.StartTarget(database.DockerKindImage, "alpine", ""); !isMissing(err, "trivy") {
		t.Fatalf("err = %v, want ErrTrivyMissing", err)
	}
	trivyBin = old

	fakeTrivy(t)
	if m.Stop() {
		t.Fatal("Stop with nothing running returned true")
	}
	if err := m.StartTarget(database.DockerKindImage, "slow", ""); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	if st := m.Status(); !st.Running || st.Total != 1 || st.Current != "image slow" {
		t.Fatalf("status = %+v", st)
	}
	start := time.Now()
	if !m.Stop() {
		t.Fatal("Stop returned false")
	}
	waitIdle(t, m)
	if time.Since(start) > 8*time.Second {
		t.Fatal("stop did not interrupt the scan")
	}
	if scans, _ := m.List(context.Background()); len(scans) != 0 {
		t.Fatalf("interrupted scan was stored: %+v", scans)
	}
}

// fakeGrype installs a stand-in grype that prints one finding for any image
// and records its arguments.
func fakeGrype(t *testing.T) (logFile string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("uses a shell script as the grype CLI")
	}
	dir := t.TempDir()
	logFile = filepath.Join(dir, "calls")
	script := "#!/bin/sh\necho \"$@\" >> '" + logFile + "'\n" +
		`echo '{"matches":[{"vulnerability":{"id":"CVE-2024-9","severity":"High","fix":{"versions":["2.0"]}},"artifact":{"name":"curl","version":"1.0","locations":[{"path":"/usr/bin/curl"}]}}]}'` + "\n"
	bin := filepath.Join(dir, "grype")
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	old := grypeBin
	grypeBin = bin
	t.Cleanup(func() { grypeBin = old })
	return logFile
}

func TestGrypeScanner(t *testing.T) {
	grypeLog := fakeGrype(t)
	trivyLog := fakeTrivy(t)
	m, db := newManager(t)
	ctx := context.Background()
	app := t.TempDir()
	write(t, filepath.Join(app, "Dockerfile"), "FROM alpine:3\nFROM debian:12\n")
	if _, err := db.InsertProject(ctx, "app", app, time.Now()); err != nil {
		t.Fatal(err)
	}

	if err := m.StartProjects(ctx, "grype"); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, m)
	scans, _ := m.List(ctx)
	if len(scans) != 2 {
		t.Fatalf("grype scans only images, got %+v", scans)
	}
	for _, s := range scans {
		if s.Kind != database.DockerKindImage || s.Summary == nil || s.Summary.High != 1 || s.Summary.Findings[0].Package != "curl" {
			t.Fatalf("scan = %+v", s)
		}
	}
	if b, _ := os.ReadFile(grypeLog); !strings.Contains(string(b), "alpine:3 -o json") {
		t.Fatalf("grype calls:\n%s", b)
	}
	if b, _ := os.ReadFile(trivyLog); len(b) != 0 {
		t.Fatalf("trivy must not run with grype selected:\n%s", b)
	}

	var ie *InputError
	if err := m.StartTarget(database.DockerKindDockerfile, app, "grype"); !errors.As(err, &ie) {
		t.Errorf("Dockerfile check with grype: %v", err)
	}
	if err := m.StartTarget(database.DockerKindImage, "alpine", "nope"); !errors.As(err, &ie) {
		t.Errorf("unknown scanner: %v", err)
	}
	old := grypeBin
	grypeBin = "heph-no-such-grype"
	defer func() { grypeBin = old }()
	if err := m.StartTarget(database.DockerKindImage, "alpine", "grype"); !isMissing(err, "grype") {
		t.Errorf("missing grype: %v", err)
	}
}
