package server

import (
	"encoding/json"
	"errors"
	"mime"
	"net/http"
	"strconv"

	"github.com/ssajaia/hephaestus/internal/database"
	"github.com/ssajaia/hephaestus/internal/dockerscan"
)

func (s *Server) handleDockerPage(w http.ResponseWriter, r *http.Request) {
	s.render(w, http.StatusOK, "docker", pageData{Title: "Docker", Active: "docker"})
}

func (s *Server) handleDockerStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.docker.Status())
}

func (s *Server) handleDockerScans(w http.ResponseWriter, r *http.Request) {
	scans, err := s.docker.List(r.Context())
	if err != nil {
		s.internalAPIError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"scans": scans})
}

// dockerStartError maps the errors of starting a scan to API responses.
func (s *Server) dockerStartError(w http.ResponseWriter, err error) {
	var ie *dockerscan.InputError
	var mt *dockerscan.MissingToolError
	switch {
	case err == nil:
		writeJSON(w, http.StatusAccepted, s.docker.Status())
	case errors.As(err, &ie):
		writeError(w, http.StatusBadRequest, ie.Msg)
	case errors.Is(err, dockerscan.ErrNothingFound):
		writeError(w, http.StatusBadRequest, "No Dockerfiles found in registered projects. Use “Scan other…” to scan a Dockerfile or image by path or name.")
	case errors.As(err, &mt):
		writeError(w, http.StatusBadRequest, mt.Tool+" is not installed or not on PATH. Install it, or choose another scanner.")
	case errors.Is(err, dockerscan.ErrBusy):
		writeError(w, http.StatusConflict, "A Docker scan is already running.")
	default:
		s.internalAPIError(w, err)
	}
}

func (s *Server) handleDockerScanProjects(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Scanner string `json:"scanner"`
	}
	if r.ContentLength != 0 { // the body is optional
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, `Invalid JSON body. Expected {"scanner": "trivy" or "grype"}.`)
			return
		}
	}
	s.dockerStartError(w, s.docker.StartProjects(r.Context(), req.Scanner))
}

func (s *Server) handleDockerScan(w http.ResponseWriter, r *http.Request) {
	if mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); mt != "application/json" {
		writeError(w, http.StatusUnsupportedMediaType, "Content-Type must be application/json")
		return
	}
	var req struct {
		Kind    string `json:"kind"`
		Target  string `json:"target"`
		Scanner string `json:"scanner"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, `Invalid JSON body. Expected {"kind": "image" or "dockerfile", "target": "...", "scanner": "trivy" or "grype"}.`)
		return
	}
	s.dockerStartError(w, s.docker.StartTarget(req.Kind, req.Target, req.Scanner))
}

func (s *Server) handleDockerStop(w http.ResponseWriter, r *http.Request) {
	if !s.docker.Stop() {
		writeError(w, http.StatusConflict, "No Docker scan is running.")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleDockerDelete(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id < 1 {
		writeError(w, http.StatusBadRequest, "Invalid scan ID.")
		return
	}
	switch err := s.docker.Delete(r.Context(), id); {
	case err == nil:
		w.WriteHeader(http.StatusNoContent)
	case errors.Is(err, database.ErrNotFound):
		writeError(w, http.StatusNotFound, "Scan not found.")
	default:
		s.internalAPIError(w, err)
	}
}
