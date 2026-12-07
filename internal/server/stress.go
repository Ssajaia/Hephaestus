package server

import (
	"encoding/json"
	"errors"
	"mime"
	"net/http"
	"strconv"

	"github.com/ssajaia/hephaestus/internal/database"
	"github.com/ssajaia/hephaestus/internal/stress"
)

// stressView is the presentation model of the stress testing panel. Results
// are rendered by the browser from the status endpoint.
type stressView struct {
	ProjectID                         int64
	Running                           bool
	URL                               string
	VUs, DurationS                    int
	MaxVUs, MinDurationS, MaxDuration int
}

func (s *Server) loadStress(r *http.Request, projectID int64) (stressView, error) {
	v := stressView{
		ProjectID: projectID, VUs: stress.DefaultVUs, DurationS: stress.DefaultDurationS,
		MaxVUs: stress.MaxVUs, MinDurationS: stress.MinDurationS, MaxDuration: stress.MaxDurationS,
	}
	run, found, err := s.stress.Status(r.Context(), projectID)
	if err != nil {
		return v, err
	}
	if found {
		v.URL, v.VUs, v.DurationS = run.URL, run.VUs, run.DurationS
		v.Running = run.Status == database.StressRunning
	}
	return v, nil
}

// stressStatus is a stress run as returned by the API.
type stressStatus struct {
	database.StressRun
	FailedPercent float64 `json:"failedPercent"`
}

func (s *Server) handleStartStress(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "Invalid project ID.")
		return
	}
	if mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); mt != "application/json" {
		writeError(w, http.StatusUnsupportedMediaType, "Content-Type must be application/json")
		return
	}
	var cfg stress.Config
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&cfg); err != nil {
		writeError(w, http.StatusBadRequest, `Invalid JSON body. Expected {"url": "...", "vus": 10, "durationS": 30}.`)
		return
	}
	if _, err := s.projects.Get(r.Context(), id); err != nil {
		s.projectLookupError(w, err)
		return
	}
	run, err := s.stress.Start(r.Context(), id, cfg)
	var ie *stress.InputError
	switch {
	case err == nil:
		writeJSON(w, http.StatusAccepted, stressStatus{run, 0})
	case errors.As(err, &ie):
		writeError(w, http.StatusBadRequest, ie.Msg)
	case errors.Is(err, stress.ErrBusy):
		writeError(w, http.StatusConflict, "A stress test is already running. Only one can run at a time.")
	default:
		s.internalAPIError(w, err)
	}
}

func (s *Server) handleStopStress(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "Invalid project ID.")
		return
	}
	if !s.stress.Stop(id) {
		writeError(w, http.StatusConflict, "No stress test is running for this project.")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleStressStatus(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "Invalid project ID.")
		return
	}
	if _, err := s.projects.Get(r.Context(), id); err != nil {
		s.projectLookupError(w, err)
		return
	}
	run, found, err := s.stress.Status(r.Context(), id)
	switch {
	case err != nil:
		s.internalAPIError(w, err)
	case !found:
		writeError(w, http.StatusNotFound, "No stress tests yet.")
	default:
		writeJSON(w, http.StatusOK, stressStatus{run, run.FailedPercent()})
	}
}

// handleStressHistory lists a project's stored stress tests, newest first.
func (s *Server) handleStressHistory(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "Invalid project ID.")
		return
	}
	if _, err := s.projects.Get(r.Context(), id); err != nil {
		s.projectLookupError(w, err)
		return
	}
	runs, err := s.stress.History(r.Context(), id)
	if err != nil {
		s.internalAPIError(w, err)
		return
	}
	out := make([]stressStatus, len(runs))
	for i, run := range runs {
		out[i] = stressStatus{run, run.FailedPercent()}
	}
	writeJSON(w, http.StatusOK, map[string]any{"runs": out})
}

// handleStressRunByID returns one stored stress test with its series.
func (s *Server) handleStressRunByID(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "Invalid project ID.")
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
	run, err := s.stress.Get(r.Context(), id, runID)
	switch {
	case errors.Is(err, database.ErrNotFound):
		writeError(w, http.StatusNotFound, "Run not found.")
	case err != nil:
		s.internalAPIError(w, err)
	default:
		writeJSON(w, http.StatusOK, stressStatus{run, run.FailedPercent()})
	}
}
