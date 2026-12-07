package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"mime"
	"net/http"
	"os"
	"strconv"

	"github.com/ssajaia/hephaestus/internal/projects"
)

const maxBodyBytes = 64 << 10

// ---- API ----

type errorResponse struct {
	Error string `json:"error"`
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, errorResponse{Error: msg})
}

func parseID(r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	return id, err == nil && id > 0
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleListProjects(w http.ResponseWriter, r *http.Request) {
	list, err := s.projects.List(r.Context())
	if err != nil {
		s.internalAPIError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

type createProjectRequest struct {
	Path string `json:"path"`
}

func (s *Server) handleCreateProject(w http.ResponseWriter, r *http.Request) {
	mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if mt != "application/json" {
		writeError(w, http.StatusUnsupportedMediaType, "Content-Type must be application/json")
		return
	}
	var req createProjectRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid JSON body. Expected {\"path\": \"/absolute/path\"}.")
		return
	}
	p, err := s.projects.Register(r.Context(), req.Path)
	var ve *projects.ValidationError
	switch {
	case err == nil:
		if _, aerr := s.analyzer.Start(p.ID, p.Path); aerr != nil {
			s.log.Error("start language analysis", "project", p.ID, "err", aerr)
		}
		w.Header().Set("Location", "/api/projects/"+strconv.FormatInt(p.ID, 10))
		writeJSON(w, http.StatusCreated, p)
	case errors.As(err, &ve):
		writeError(w, http.StatusBadRequest, ve.Msg)
	case errors.Is(err, projects.ErrDuplicate):
		writeError(w, http.StatusConflict, "This directory is already registered.")
	default:
		s.internalAPIError(w, err)
	}
}

func (s *Server) handleGetProject(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "Invalid project ID.")
		return
	}
	p, err := s.projects.Get(r.Context(), id)
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, p)
	case errors.Is(err, projects.ErrNotFound):
		writeError(w, http.StatusNotFound, "Project not found.")
	default:
		s.internalAPIError(w, err)
	}
}

func (s *Server) handleDeleteProject(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "Invalid project ID.")
		return
	}
	err := s.projects.Remove(r.Context(), id)
	switch {
	case err == nil:
		w.WriteHeader(http.StatusNoContent)
	case errors.Is(err, projects.ErrNotFound):
		writeError(w, http.StatusNotFound, "Project not found.")
	default:
		s.internalAPIError(w, err)
	}
}

func (s *Server) internalAPIError(w http.ResponseWriter, err error) {
	s.log.Error("internal error", "err", err)
	writeError(w, http.StatusInternalServerError, "Internal server error. See the Heph log for details.")
}

// ---- Pages ----

type projectView struct {
	projects.Project
	Exists bool
}

func view(p projects.Project) projectView {
	info, err := os.Stat(p.Path)
	return projectView{Project: p, Exists: err == nil && info.IsDir()}
}

type pageData struct {
	Title  string
	Active string
	Data   any
}

func (s *Server) render(w http.ResponseWriter, status int, page string, data pageData) {
	t, ok := s.pages[page]
	if !ok {
		http.Error(w, "unknown page", http.StatusInternalServerError)
		return
	}
	var buf bytes.Buffer
	if err := t.Execute(&buf, data); err != nil {
		s.log.Error("render template", "page", page, "err", err)
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = buf.WriteTo(w)
}

func (s *Server) renderError(w http.ResponseWriter, status int, msg string) {
	s.render(w, status, "error", pageData{
		Title: http.StatusText(status),
		Data:  map[string]any{"Status": status, "Message": msg},
	})
}

type dashboardData struct {
	Total    int
	Missing  int
	Latest   *projectView
	Projects []projectView
}

func (s *Server) handleDashboard(w http.ResponseWriter, r *http.Request) {
	list, err := s.projects.List(r.Context())
	if err != nil {
		s.log.Error("list projects", "err", err)
		s.renderError(w, http.StatusInternalServerError, "Could not load projects.")
		return
	}
	d := dashboardData{Total: len(list)}
	for _, p := range list {
		v := view(p)
		if !v.Exists {
			d.Missing++
		}
		if d.Latest == nil || p.RegisteredAt.After(d.Latest.RegisteredAt) {
			lv := v
			d.Latest = &lv
		}
		d.Projects = append(d.Projects, v)
	}
	s.render(w, http.StatusOK, "dashboard", pageData{Title: "Dashboard", Active: "dashboard", Data: d})
}

func (s *Server) handleProjectsPage(w http.ResponseWriter, r *http.Request) {
	list, err := s.projects.List(r.Context())
	if err != nil {
		s.log.Error("list projects", "err", err)
		s.renderError(w, http.StatusInternalServerError, "Could not load projects.")
		return
	}
	views := make([]projectView, 0, len(list))
	for _, p := range list {
		views = append(views, view(p))
	}
	s.render(w, http.StatusOK, "projects", pageData{Title: "Projects", Active: "projects", Data: views})
}

func (s *Server) handleProjectPage(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r)
	if !ok {
		s.renderError(w, http.StatusNotFound, "Project not found.")
		return
	}
	p, err := s.projects.Get(r.Context(), id)
	if errors.Is(err, projects.ErrNotFound) {
		s.renderError(w, http.StatusNotFound, "Project not found. It may have been removed.")
		return
	}
	if err != nil {
		s.log.Error("get project", "err", err)
		s.renderError(w, http.StatusInternalServerError, "Could not load project.")
		return
	}
	a, found, err := s.analyzer.Result(r.Context(), id)
	if err != nil {
		s.log.Error("get language analysis", "err", err)
		s.renderError(w, http.StatusInternalServerError, "Could not load language statistics.")
		return
	}
	runPanels, err := s.loadPanels(r.Context(), id, p.Path, r.URL.Query())
	if err != nil {
		s.log.Error("load run results", "err", err)
		s.renderError(w, http.StatusInternalServerError, "Could not load run results.")
		return
	}
	stressPanel, err := s.loadStress(r, id)
	if err != nil {
		s.log.Error("load stress test", "err", err)
		s.renderError(w, http.StatusInternalServerError, "Could not load stress test results.")
		return
	}
	data := struct {
		projectView
		Languages languageView
		Panels    []runPanelView
		Stress    stressView
	}{view(p), buildLanguageView(a, found), runPanels, stressPanel}
	s.render(w, http.StatusOK, "project", pageData{Title: p.Name, Active: "projects", Data: data})
}

func (s *Server) handleNotFound(w http.ResponseWriter, r *http.Request) {
	if len(r.URL.Path) >= 5 && r.URL.Path[:5] == "/api/" {
		writeError(w, http.StatusNotFound, "Not found.")
		return
	}
	s.renderError(w, http.StatusNotFound, "Page not found.")
}
