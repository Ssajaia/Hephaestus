package runner

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/ssajaia/hephaestus/internal/database"
)

func TestValidImage(t *testing.T) {
	for _, ok := range []string{"golang:1", "golangci/golangci-lint:latest", "ghcr.io/astral-sh/ruff:latest", "mcr.microsoft.com/dotnet/sdk:9.0", "x@sha256:abc123"} {
		if !ValidImage(ok) {
			t.Errorf("%q rejected", ok)
		}
	}
	for _, bad := range []string{"", "-v", "--privileged", "a b", "a;b", "a$(b)", "a,b", strings.Repeat("a", 201)} {
		if ValidImage(bad) {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestDockerArgs(t *testing.T) {
	got, err := dockerArgs("heph-1", "/home/u/proj", "golang:1", false, []string{"go", "test", "./..."})
	if err != nil {
		t.Fatal(err)
	}
	line := strings.Join(got, " ")
	for _, want := range []string{
		"run --rm --init --name heph-1",
		"--mount type=bind,source=/home/u/proj,target=/work ",
		"type=volume,source=heph-cache,target=/root/.cache",
		"-w /work",
	} {
		if !strings.Contains(line, want) {
			t.Errorf("missing %q in %s", want, line)
		}
	}
	if !strings.HasSuffix(line, "golang:1 go test ./...") {
		t.Errorf("image and command must come last: %s", line)
	}
	// The empty entrypoint is a separate empty argument.
	for i, a := range got {
		if a == "--entrypoint" && got[i+1] != "" {
			t.Errorf("entrypoint = %q", got[i+1])
		}
	}
	ro, _ := dockerArgs("n", "/p", "img", true, []string{"x"})
	if !strings.Contains(strings.Join(ro, " "), "target=/work,readonly") {
		t.Errorf("read-only mount missing: %v", ro)
	}
	if _, err := dockerArgs("n", "/a,b", "img", false, []string{"x"}); !errors.Is(err, ErrDockerPath) {
		t.Errorf("comma path: %v", err)
	}
}

func TestDockerHint(t *testing.T) {
	cases := map[string]string{
		"docker: Cannot connect to the Docker daemon at unix:///var/run/docker.sock. Is the docker daemon running?":                     "not running",
		"Unable to find image 'nope:1' locally\ndocker: Error response from daemon: pull access denied for nope":                        "find that image",
		"failed to connect to the docker API at unix:///var/run/docker.sock; check if the path is correct and if the daemon is running": "not running",
		"some other failure": "",
	}
	for stderr, want := range cases {
		got := dockerHint(Result{ExitCode: 125, Status: StatusFailed, Stderr: stderr})
		if want == "" && got != "" || !strings.Contains(got, want) {
			t.Errorf("%q: hint = %q, want %q", stderr, got, want)
		}
	}
}

// fakeDocker installs a stand-in docker CLI that records its arguments and
// behaves like a linter that found one issue at a container path.
func fakeDocker(t *testing.T) (argsFile string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("uses a shell script as the docker CLI")
	}
	dir := t.TempDir()
	argsFile = filepath.Join(dir, "args")
	script := "#!/bin/sh\nif [ \"$1\" = rm ]; then echo \"$@\" >> '" + argsFile + ".rm'; exit 0; fi\n" +
		"printf '%s\\n' \"$@\" > '" + argsFile + "'\n" +
		"echo '/work/main.go:3:2: unreachable code' >&2\nexit 1\n"
	bin := filepath.Join(dir, "docker")
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	old := dockerBin
	dockerBin = bin
	t.Cleanup(func() { dockerBin = old })
	return argsFile
}

func TestServiceRunsInDocker(t *testing.T) {
	argsFile := fakeDocker(t)
	s, _, p := newService(t)
	ctx := context.Background()
	touch(t, p.Path, "main.go", "package main")

	if _, err := s.SetImage(ctx, database.RunKindLint, p.ID, "--privileged"); err == nil {
		t.Fatal("option-like image accepted")
	}
	if _, err := s.SetImage(ctx, database.RunKindLint, p.ID, "golangci/golangci-lint:latest"); err != nil {
		t.Fatal(err)
	}
	if img, _ := s.Image(ctx, database.RunKindTest, p.ID); img != "" {
		t.Fatalf("test image changed: %q", img)
	}
	if _, err := s.SetCommand(ctx, database.RunKindLint, p.ID, "golangci-lint run"); err != nil {
		t.Fatal(err)
	}

	run, err := s.Run(ctx, database.RunKindLint, p.ID, p.Path)
	if err != nil {
		t.Fatal(err)
	}
	if run.Command != "(docker golangci/golangci-lint:latest) golangci-lint run" {
		t.Fatalf("command = %q", run.Command)
	}
	if run.Lint == nil || len(run.Lint.Issues) != 1 || run.Lint.Issues[0].File != "main.go" {
		t.Fatalf("container path not mapped to the project file: %+v", run.Lint)
	}
	b, _ := os.ReadFile(argsFile)
	args := string(b)
	for _, want := range []string{"run\n", "--rm\n", "--entrypoint\n\ngolangci/golangci-lint:latest\ngolangci-lint\nrun\n", "source=" + p.Path + ",target=/work\n"} {
		if !strings.Contains(args, want) {
			t.Errorf("docker args missing %q:\n%s", want, args)
		}
	}
	if _, err := os.Stat(argsFile + ".rm"); err == nil {
		t.Error("container removed after a normal exit")
	}

	// Security scans mount the project read-only.
	if _, err := s.SetImage(ctx, database.RunKindSecurity, p.ID, "aquasec/trivy:latest"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetCommand(ctx, database.RunKindSecurity, p.ID, "trivy fs ."); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Run(ctx, database.RunKindSecurity, p.ID, p.Path); err != nil {
		t.Fatal(err)
	}
	b, _ = os.ReadFile(argsFile)
	if !strings.Contains(string(b), "target=/work,readonly\n") {
		t.Errorf("security mount not read-only:\n%s", b)
	}
}

func TestServiceDockerMissing(t *testing.T) {
	old := dockerBin
	dockerBin = "heph-no-such-docker"
	t.Cleanup(func() { dockerBin = old })
	s, _, p := newService(t)
	ctx := context.Background()
	if _, err := s.SetImage(ctx, database.RunKindTest, p.ID, "golang:1"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetCommand(ctx, database.RunKindTest, p.ID, "go test ./..."); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Run(ctx, database.RunKindTest, p.ID, p.Path); !errors.Is(err, ErrDockerMissing) {
		t.Fatalf("err = %v, want ErrDockerMissing", err)
	}
	if s.Running(database.RunKindTest, p.ID) {
		t.Fatal("run left marked as running")
	}
}

func TestDetectKindSuggestsImages(t *testing.T) {
	dir := t.TempDir()
	touch(t, dir, "go.mod", "module x")
	touch(t, dir, "package.json", `{"scripts":{"lint":"x"}}`)
	images := map[string]string{}
	for _, kind := range []string{database.RunKindTest, database.RunKindLint, database.RunKindSecurity} {
		for _, sug := range DetectKind(kind, dir) {
			images[sug.Tool] = sug.Image
		}
	}
	if images["Go"] != "golang:1" || images["golangci-lint"] == "" || images["trivy"] != "aquasec/trivy:latest" {
		t.Fatalf("images = %v", images)
	}
	if images["npm"] != "" || images["npm audit"] != "" {
		t.Fatalf("npm must have no image (needs installed dependencies): %v", images)
	}
}
