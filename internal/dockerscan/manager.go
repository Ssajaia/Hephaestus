// Package dockerscan scans Dockerfiles for misconfigurations and Docker images
// for known vulnerabilities with Trivy (or Grype for images), in the
// background, and stores the latest result per target.
package dockerscan

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/ssajaia/hephaestus/internal/database"
	"github.com/ssajaia/hephaestus/internal/languages"
	"github.com/ssajaia/hephaestus/internal/runner"
)

// Errors. Messages are safe to show users.
var (
	ErrBusy         = errors.New("a Docker scan is already running")
	ErrNothingFound = errors.New("no Dockerfiles found in registered projects")
)

// Scanner engines. Trivy scans images and checks Dockerfiles; Grype scans
// images only.
const (
	ScannerTrivy = "trivy"
	ScannerGrype = "grype"
)

// MissingToolError reports a scanner that is not installed.
type MissingToolError struct{ Tool string }

func (e *MissingToolError) Error() string { return e.Tool + " is not installed or not on PATH" }

// InputError is a validation error safe to show to the user.
type InputError struct{ Msg string }

func (e *InputError) Error() string { return e.Msg }

// Scanner CLIs; replaced in tests.
var (
	trivyBin = "trivy"
	grypeBin = "grype"
)

// maxReport bounds the Trivy report read from a scan; larger ones fail to parse.
const maxReport = 32 << 20

// Target is one thing to scan.
type Target struct {
	Scanner   string // ScannerTrivy or ScannerGrype
	Kind      string // database.DockerKindDockerfile or DockerKindImage
	Ref       string // directory or Dockerfile path, or image reference
	Origin    string
	ProjectID *int64
}

// Status describes the running scan job.
type Status struct {
	Running bool   `json:"running"`
	Total   int    `json:"total"`
	Done    int    `json:"done"`
	Current string `json:"current"`
}

type job struct {
	total, done int
	current     string
	cancel      context.CancelFunc
	stopped     bool
}

// Manager runs scan jobs one at a time.
type Manager struct {
	db  *database.DB
	log *slog.Logger

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	mu  sync.Mutex
	job *job
}

// NewManager returns a Manager. Call Close to stop a running job.
func NewManager(db *database.DB, log *slog.Logger) *Manager {
	ctx, cancel := context.WithCancel(context.Background())
	return &Manager{db: db, log: log, ctx: ctx, cancel: cancel}
}

// normalizeScanner returns a valid scanner name ("" means Trivy).
func normalizeScanner(scanner string) (string, error) {
	switch scanner {
	case "", ScannerTrivy:
		return ScannerTrivy, nil
	case ScannerGrype:
		return ScannerGrype, nil
	}
	return "", &InputError{"Unknown scanner."}
}

// StartProjects scans every Dockerfile under the registered projects, and the
// base images they use. With Grype only the images are scanned, because
// Dockerfile checks need Trivy.
func (m *Manager) StartProjects(ctx context.Context, scanner string) error {
	scanner, err := normalizeScanner(scanner)
	if err != nil {
		return err
	}
	projects, err := m.db.ListProjects(ctx)
	if err != nil {
		return err
	}
	var targets []Target
	images := map[string]bool{}
	for _, p := range projects {
		files := FindDockerfiles(p.Path)
		if len(files) == 0 {
			continue
		}
		pid := p.ID
		if scanner == ScannerTrivy {
			targets = append(targets, Target{Scanner: scanner, Kind: database.DockerKindDockerfile, Ref: p.Path, Origin: p.Name, ProjectID: &pid})
		}
		for _, f := range files {
			for _, img := range BaseImages(filepath.Join(p.Path, filepath.FromSlash(f))) {
				if images[img] || len(images) >= maxImages {
					continue
				}
				images[img] = true
				targets = append(targets, Target{Scanner: scanner, Kind: database.DockerKindImage, Ref: img, Origin: p.Name + " · " + f, ProjectID: &pid})
			}
		}
	}
	if len(targets) == 0 {
		return ErrNothingFound
	}
	return m.start(targets)
}

// StartTarget scans one image reference or one Dockerfile (or a folder with
// Dockerfiles) given by absolute path.
func (m *Manager) StartTarget(kind, ref, scanner string) error {
	scanner, err := normalizeScanner(scanner)
	if err != nil {
		return err
	}
	ref = strings.TrimSpace(ref)
	switch kind {
	case database.DockerKindImage:
		if !runner.ValidImage(ref) {
			return &InputError{"Enter a valid image name, e.g. nginx:latest or ghcr.io/owner/app:1.2."}
		}
	case database.DockerKindDockerfile:
		if scanner != ScannerTrivy {
			return &InputError{"Only Trivy checks Dockerfiles. Choose Trivy, or scan an image."}
		}
		if err := checkPath(ref); err != nil {
			return err
		}
		ref = filepath.Clean(ref)
	default:
		return &InputError{"Unknown scan type."}
	}
	return m.start([]Target{{Scanner: scanner, Kind: kind, Ref: ref, Origin: "manual"}})
}

func checkPath(p string) error {
	if !filepath.IsAbs(p) {
		return &InputError{"Enter an absolute path to a Dockerfile or a folder."}
	}
	info, err := os.Stat(p)
	switch {
	case err != nil:
		return &InputError{"That path does not exist or cannot be read."}
	case info.IsDir():
		if len(FindDockerfiles(p)) == 0 {
			return &InputError{"No Dockerfile found in that folder."}
		}
	case !info.Mode().IsRegular():
		return &InputError{"That path is not a file or folder."}
	default:
		if lang, ok := languages.Identify(p); !ok || lang != "Dockerfile" {
			return &InputError{"That file is not a Dockerfile. Dockerfiles are named Dockerfile, Dockerfile.*, *.dockerfile or Containerfile."}
		}
	}
	return nil
}

func (m *Manager) start(targets []Target) error {
	tool, bin := "trivy", trivyBin
	if targets[0].Scanner == ScannerGrype {
		tool, bin = "grype", grypeBin
	}
	if _, err := exec.LookPath(bin); err != nil {
		return &MissingToolError{tool}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.job != nil {
		return ErrBusy
	}
	if m.ctx.Err() != nil {
		return errors.New("scanner is shut down")
	}
	ctx, cancel := context.WithCancel(m.ctx)
	j := &job{total: len(targets), cancel: cancel}
	m.job = j
	m.wg.Add(1)
	go m.execute(ctx, targets, j)
	return nil
}

func (m *Manager) execute(ctx context.Context, targets []Target, j *job) {
	defer m.wg.Done()
	defer j.cancel()
	for _, t := range targets {
		if ctx.Err() != nil {
			break
		}
		m.mu.Lock()
		j.current = label(t)
		m.mu.Unlock()

		scan := m.scan(ctx, t)
		if ctx.Err() != nil {
			break // stopped or shutting down: the interrupted result is not kept
		}
		saveCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		if err := m.db.SaveDockerScan(saveCtx, scan); err != nil {
			m.log.Warn("save docker scan", "target", t.Ref, "err", err)
		}
		cancel()
		m.mu.Lock()
		j.done++
		m.mu.Unlock()
	}
	m.mu.Lock()
	m.job = nil
	m.mu.Unlock()
}

func label(t Target) string {
	if t.Kind == database.DockerKindImage {
		return "image " + t.Ref
	}
	return "Dockerfiles in " + t.Ref
}

// scan runs Trivy for one target.
func (m *Manager) scan(ctx context.Context, t Target) database.DockerScan {
	scan := database.DockerScan{Kind: t.Kind, Target: t.Ref, Origin: t.Origin, ProjectID: t.ProjectID, StartedAt: time.Now()}
	spec := runner.Spec{MaxOutput: maxReport}
	var keep func(string) bool
	switch t.Kind {
	case database.DockerKindImage:
		spec.Dir = os.TempDir()
		spec.Args = []string{trivyBin, "image", "--format", "json", "--quiet", "--scanners", "vuln", t.Ref}
		if t.Scanner == ScannerGrype {
			spec.Args = []string{grypeBin, t.Ref, "-o", "json"}
		}
	default:
		dir := t.Ref
		keep = isDockerfileTarget
		if info, err := os.Stat(t.Ref); err == nil && !info.IsDir() {
			dir = filepath.Dir(t.Ref)
			only := filepath.Base(t.Ref)
			keep = func(target string) bool { return target == only }
		}
		spec.Dir = dir
		spec.Args = []string{trivyBin, "config", "--format", "json", "--quiet", "."}
	}
	res, err := runner.Run(ctx, spec)
	scan.DurationMS = time.Since(scan.StartedAt).Milliseconds()
	if err != nil {
		scan.Status, scan.Error = database.DockerScanError, err.Error()
		return scan
	}
	sum := runner.ParseTrivyReport(res.Stdout, keep)
	if t.Kind == database.DockerKindImage {
		sum = runner.ParseSecurityOutput(res.Stdout, "")
	}
	if sum != nil {
		scan.Status, scan.Summary = database.DockerScanOK, sum
		return scan
	}
	scan.Status, scan.Error = database.DockerScanError, failure(res)
	return scan
}

// isDockerfileTarget reports whether a Trivy result target is a Dockerfile;
// `trivy config` also reports Terraform, Kubernetes and other files.
func isDockerfileTarget(target string) bool {
	lang, ok := languages.Identify(target)
	return ok && lang == "Dockerfile"
}

// failure explains why no report could be read.
func failure(res runner.Result) string {
	if res.Error != "" {
		return res.Error
	}
	var lines []string
	for _, l := range strings.Split(res.Stderr, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			lines = append(lines, l)
		}
	}
	if len(lines) == 0 {
		return fmt.Sprintf("Trivy exited with code %d without a report.", res.ExitCode)
	}
	msg := lines[len(lines)-1]
	if len(msg) > 400 {
		msg = msg[:400] + "…"
	}
	return msg
}

// Stop ends the running job after killing the current scan. It reports
// whether a job was running.
func (m *Manager) Stop() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.job == nil {
		return false
	}
	m.job.stopped = true
	m.job.cancel()
	return true
}

// Status returns the progress of the running job.
func (m *Manager) Status() Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.job == nil {
		return Status{}
	}
	return Status{Running: true, Total: m.job.total, Done: m.job.done, Current: m.job.current}
}

// List returns the stored scans.
func (m *Manager) List(ctx context.Context) ([]database.DockerScan, error) {
	return m.db.ListDockerScans(ctx)
}

// Delete removes one stored scan.
func (m *Manager) Delete(ctx context.Context, id int64) error {
	return m.db.DeleteDockerScan(ctx, id)
}

// Close stops a running job and waits for it to finish.
func (m *Manager) Close() {
	m.cancel()
	m.wg.Wait()
}
