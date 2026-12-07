package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/ssajaia/hephaestus/internal/database"
	"github.com/ssajaia/hephaestus/internal/runner"
)

// panelInfo holds the fixed texts of a run panel.
type panelInfo struct {
	Kind, Title, CommandLabel, RunLabel, PassLabel, FailLabel, EmptyTitle string
	Examples                                                              []string
}

// panels lists the run panels shown on the project page, in order.
var panels = []panelInfo{
	{
		Kind: database.RunKindTest, Title: "Tests", CommandLabel: "Test command", RunLabel: "Run tests",
		PassLabel: "PASSED", FailLabel: "FAILED", EmptyTitle: "No test runs yet",
		Examples: []string{"go test ./...", "npm test", "pytest"},
	},
	{
		Kind: database.RunKindLint, Title: "Code quality", CommandLabel: "Lint command", RunLabel: "Run checks",
		PassLabel: "NO ISSUES", FailLabel: "ISSUES FOUND", EmptyTitle: "No checks run yet",
		Examples: []string{"golangci-lint run", "npx eslint .", "ruff check ."},
	},
	{
		Kind: database.RunKindSecurity, Title: "Security", CommandLabel: "Scan command", RunLabel: "Run scan",
		PassLabel: "NO FINDINGS", FailLabel: "FINDINGS", EmptyTitle: "No scans run yet",
		Examples: []string{"trivy fs --scanners vuln,secret --exit-code 1 --format json --quiet .", "govulncheck ./...", "npm audit"},
	},
}

// runPanelView is the presentation model of one run panel.
type runPanelView struct {
	panelInfo
	ProjectID int64
	Command   string
	Image     string
	Detected  []runner.Suggestion
	Running   bool
	HasRun    bool
	Run       database.CommandRun // the selected run: the latest unless the URL asks for another
	IsLatest  bool
	History   []database.RunBrief
}

// statusLabel is the heading shown for a run of a panel.
func statusLabel(p runPanelView, status string) string {
	switch status {
	case runner.StatusPassed:
		return p.PassLabel
	case runner.StatusFailed:
		return p.FailLabel
	case runner.StatusTimedOut:
		return "TIMED OUT"
	case runner.StatusStopped:
		return "STOPPED"
	}
	return "ERROR"
}

// loadPanels builds the run panels. query may select an older run of a kind
// with ?<kind>=<run id>.
func (s *Server) loadPanels(ctx context.Context, projectID int64, dir string, query url.Values) ([]runPanelView, error) {
	views := make([]runPanelView, 0, len(panels))
	for _, info := range panels {
		cmd, err := s.runner.Command(ctx, info.Kind, projectID)
		if err != nil {
			return nil, err
		}
		img, err := s.runner.Image(ctx, info.Kind, projectID)
		if err != nil {
			return nil, err
		}
		history, err := s.runner.History(ctx, info.Kind, projectID)
		if err != nil {
			return nil, err
		}
		var run database.CommandRun
		found, isLatest := false, true
		if id, err := strconv.ParseInt(query.Get(info.Kind), 10, 64); err == nil && id > 0 {
			if run, found, err = s.runner.Get(ctx, info.Kind, projectID, id); err != nil {
				return nil, err
			}
			isLatest = !found
		}
		if !found {
			if run, found, err = s.runner.Latest(ctx, info.Kind, projectID); err != nil {
				return nil, err
			}
		}
		views = append(views, runPanelView{
			panelInfo: info, ProjectID: projectID, Command: cmd, Image: img,
			Detected: runner.DetectKind(info.Kind, dir),
			Running:  s.runner.Running(info.Kind, projectID), HasRun: found, Run: run,
			IsLatest: isLatest, History: history,
		})
	}
	return views, nil
}

// withKind serves a {kind} handler on a path without a {kind} segment.
func withKind(kind string, h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		r.SetPathValue("kind", kind)
		h(w, r)
	}
}

// parseKind validates the {kind} path segment.
func parseKind(w http.ResponseWriter, r *http.Request) (string, bool) {
	kind := r.PathValue("kind")
	if !database.ValidRunKind(kind) {
		writeError(w, http.StatusNotFound, "Unknown run kind.")
		return "", false
	}
	return kind, true
}

type commandRequest struct {
	Command string  `json:"command"`
	Image   *string `json:"image"` // Docker image; omitted keeps the stored one, "" runs on the host
}

func (s *Server) handleSetCommand(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "Invalid project ID.")
		return
	}
	kind, ok := parseKind(w, r)
	if !ok {
		return
	}
	if mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); mt != "application/json" {
		writeError(w, http.StatusUnsupportedMediaType, "Content-Type must be application/json")
		return
	}
	var req commandRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, `Invalid JSON body. Expected {"command": "..."}.`)
		return
	}
	var ie *runner.InputError
	if req.Image != nil {
		// Validate before writing anything so a bad image changes nothing.
		if img := strings.TrimSpace(*req.Image); img != "" && !runner.ValidImage(img) {
			writeError(w, http.StatusBadRequest, "Invalid Docker image name.")
			return
		}
	}
	cmd, err := s.runner.SetCommand(r.Context(), kind, id, req.Command)
	image := ""
	if err == nil && req.Image != nil {
		image, err = s.runner.SetImage(r.Context(), kind, id, *req.Image)
	} else if err == nil {
		image, err = s.runner.Image(r.Context(), kind, id)
	}
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, map[string]string{"command": cmd, "image": image})
	case errors.As(err, &ie):
		writeError(w, http.StatusBadRequest, ie.Msg)
	case errors.Is(err, database.ErrNotFound):
		writeError(w, http.StatusNotFound, "Project not found.")
	default:
		s.internalAPIError(w, err)
	}
}

// handleRun starts a project's command of a kind in the background and
// responds at once. Progress is read from the status endpoint.
func (s *Server) handleRun(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "Invalid project ID.")
		return
	}
	kind, ok := parseKind(w, r)
	if !ok {
		return
	}
	p, err := s.projects.Get(r.Context(), id)
	if err != nil {
		s.projectLookupError(w, err)
		return
	}
	if info, err := os.Stat(p.Path); err != nil || !info.IsDir() {
		writeError(w, http.StatusConflict, "The project directory no longer exists or is not accessible.")
		return
	}
	err = s.runner.Start(kind, p.ID, p.Path)
	switch {
	case err == nil:
		writeJSON(w, http.StatusAccepted, s.runner.Status(kind, p.ID))
	case errors.Is(err, runner.ErrNoCommand):
		writeError(w, http.StatusBadRequest, "No command configured and nothing detected for this project. Enter a command first.")
	case errors.Is(err, runner.ErrDockerMissing):
		writeError(w, http.StatusBadRequest, "Docker is not installed or not on PATH. Install Docker or clear the Docker image field.")
	case errors.Is(err, runner.ErrDockerPath):
		writeError(w, http.StatusBadRequest, "This project's path contains a comma, which Docker mounts do not support. Clear the Docker image field.")
	case errors.Is(err, runner.ErrBusy):
		writeError(w, http.StatusConflict, "This command is already running for this project.")
	case errors.Is(err, database.ErrNotFound):
		writeError(w, http.StatusNotFound, "Project not found.")
	default:
		s.internalAPIError(w, err)
	}
}

// handleRunStatus reports whether a run of the kind is in progress.
func (s *Server) handleRunStatus(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "Invalid project ID.")
		return
	}
	kind, ok := parseKind(w, r)
	if !ok {
		return
	}
	if _, err := s.projects.Get(r.Context(), id); err != nil {
		s.projectLookupError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.runner.Status(kind, id))
}

// handleStopRun stops the run of the kind in progress.
func (s *Server) handleStopRun(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "Invalid project ID.")
		return
	}
	kind, ok := parseKind(w, r)
	if !ok {
		return
	}
	if !s.runner.Stop(kind, id) {
		writeError(w, http.StatusConflict, "Nothing is running here.")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleRunHistory lists the stored runs of a kind, newest first.
func (s *Server) handleRunHistory(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "Invalid project ID.")
		return
	}
	kind, ok := parseKind(w, r)
	if !ok {
		return
	}
	if _, err := s.projects.Get(r.Context(), id); err != nil {
		s.projectLookupError(w, err)
		return
	}
	runs, err := s.runner.History(r.Context(), kind, id)
	if err != nil {
		s.internalAPIError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"runs": runs})
}

// handleRunByID returns one stored run with its full output.
func (s *Server) handleRunByID(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "Invalid project ID.")
		return
	}
	kind, ok := parseKind(w, r)
	if !ok {
		return
	}
	runID, err := strconv.ParseInt(r.PathValue("runId"), 10, 64)
	if err != nil || runID < 1 {
		writeError(w, http.StatusBadRequest, "Invalid run ID.")
		return
	}
	if _, err := s.projects.Get(r.Context(), id); err != nil {
		s.projectLookupError(w, err)
		return
	}
	run, found, err := s.runner.Get(r.Context(), kind, id, runID)
	switch {
	case err != nil:
		s.internalAPIError(w, err)
	case !found:
		writeError(w, http.StatusNotFound, "Run not found.")
	default:
		writeJSON(w, http.StatusOK, run)
	}
}

func (s *Server) handleLatestRun(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "Invalid project ID.")
		return
	}
	kind, ok := parseKind(w, r)
	if !ok {
		return
	}
	if _, err := s.projects.Get(r.Context(), id); err != nil {
		s.projectLookupError(w, err)
		return
	}
	run, found, err := s.runner.Latest(r.Context(), kind, id)
	switch {
	case err != nil:
		s.internalAPIError(w, err)
	case !found:
		writeError(w, http.StatusNotFound, "No runs yet.")
	default:
		writeJSON(w, http.StatusOK, run)
	}
}

// formatDuration renders milliseconds as "850ms", "12.34s" or "2m 05s".
func formatDuration(ms int64) string {
	d := time.Duration(ms) * time.Millisecond
	switch {
	case d < time.Second:
		return fmt.Sprintf("%dms", ms)
	case d < time.Minute:
		return fmt.Sprintf("%.2fs", d.Seconds())
	default:
		return fmt.Sprintf("%dm %02ds", int(d.Minutes()), int(d.Seconds())%60)
	}
}
