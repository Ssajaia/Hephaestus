package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"os"
	"time"

	"github.com/ssajaia/hephaestus/internal/database"
	"github.com/ssajaia/hephaestus/internal/runner"
)

// testsView is the presentation model for the test results console.
type testsView struct {
	Command  string
	Detected []runner.Suggestion
	Running  bool
	HasRun   bool
	Run      database.CommandRun
}

func (s *Server) loadTestsView(ctx context.Context, projectID int64, dir string) (testsView, error) {
	cmd, err := s.runner.TestCommand(ctx, projectID)
	if err != nil {
		return testsView{}, err
	}
	run, found, err := s.runner.LatestTestRun(ctx, projectID)
	if err != nil {
		return testsView{}, err
	}
	return testsView{Command: cmd, Detected: runner.Detect(dir), Running: s.runner.Running(projectID), HasRun: found, Run: run}, nil
}

type testCommandRequest struct {
	Command string `json:"command"`
}

func (s *Server) handleSetTestCommand(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "Invalid project ID.")
		return
	}
	if mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); mt != "application/json" {
		writeError(w, http.StatusUnsupportedMediaType, "Content-Type must be application/json")
		return
	}
	var req testCommandRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, `Invalid JSON body. Expected {"command": "go test ./..."}.`)
		return
	}
	cmd, err := s.runner.SetTestCommand(r.Context(), id, req.Command)
	var ie *runner.InputError
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, map[string]string{"command": cmd})
	case errors.As(err, &ie):
		writeError(w, http.StatusBadRequest, ie.Msg)
	case errors.Is(err, database.ErrNotFound):
		writeError(w, http.StatusNotFound, "Project not found.")
	default:
		s.internalAPIError(w, err)
	}
}

// handleRunTests runs the test command and responds when it has finished.
func (s *Server) handleRunTests(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "Invalid project ID.")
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

	// The response is written only after the command finishes, which can
	// exceed the server's default write timeout.
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(s.runner.Timeout() + time.Minute))

	// Detach from the request so the run completes and is saved even if the
	// browser navigates away.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), s.runner.Timeout()+time.Minute)
	defer cancel()
	run, err := s.runner.RunTests(ctx, p.ID, p.Path)
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, run)
	case errors.Is(err, runner.ErrNoCommand):
		writeError(w, http.StatusBadRequest, "No test command configured and no known build tool detected. Enter a command first.")
	case errors.Is(err, runner.ErrBusy):
		writeError(w, http.StatusConflict, "A test run is already in progress for this project.")
	case errors.Is(err, database.ErrNotFound):
		writeError(w, http.StatusNotFound, "Project not found.")
	default:
		s.internalAPIError(w, err)
	}
}

func (s *Server) handleLatestTestRun(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "Invalid project ID.")
		return
	}
	if _, err := s.projects.Get(r.Context(), id); err != nil {
		s.projectLookupError(w, err)
		return
	}
	run, found, err := s.runner.LatestTestRun(r.Context(), id)
	switch {
	case err != nil:
		s.internalAPIError(w, err)
	case !found:
		writeError(w, http.StatusNotFound, "No test runs yet.")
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
