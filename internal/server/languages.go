package server

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/ssajaia/hephaestus/internal/database"
	"github.com/ssajaia/hephaestus/internal/languages"
	"github.com/ssajaia/hephaestus/internal/projects"
)

// languageSegment is one language in the distribution bar and legend.
type languageSegment struct {
	database.LanguageStat
	Color string
	X     float64 // bar offset in percent
}

// languageView is the presentation model for the language section.
type languageView struct {
	Analyzed bool // an analysis record exists
	Running  bool
	Failed   bool
	Error    string
	Result   database.LanguageAnalysis
	Segments []languageSegment
}

func buildLanguageView(a database.LanguageAnalysis, found bool) languageView {
	v := languageView{Analyzed: found, Result: a}
	if !found {
		return v
	}
	v.Running = a.Status == database.AnalysisRunning
	v.Failed = a.Status == database.AnalysisFailed
	v.Error = a.Error
	x := 0.0
	for _, s := range a.Stats {
		v.Segments = append(v.Segments, languageSegment{LanguageStat: s, Color: languages.Color(s.Language), X: x})
		x += s.Percent
	}
	return v
}

type languageResponse struct {
	database.LanguageAnalysis
	Analyzed bool `json:"analyzed"`
}

func (s *Server) handleGetLanguages(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "Invalid project ID.")
		return
	}
	if _, err := s.projects.Get(r.Context(), id); err != nil {
		s.projectLookupError(w, err)
		return
	}
	a, found, err := s.analyzer.Result(r.Context(), id)
	if err != nil {
		s.internalAPIError(w, err)
		return
	}
	if !found {
		a = database.LanguageAnalysis{ProjectID: id, Stats: []database.LanguageStat{}}
	}
	writeJSON(w, http.StatusOK, languageResponse{LanguageAnalysis: a, Analyzed: found})
}

func (s *Server) handleScanLanguages(w http.ResponseWriter, r *http.Request) {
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
	started, err := s.analyzer.Start(p.ID, p.Path)
	if err != nil {
		s.internalAPIError(w, err)
		return
	}
	status := "started"
	if !started {
		status = "already running"
	}
	writeJSON(w, http.StatusAccepted, map[string]string{"status": status})
}

func (s *Server) projectLookupError(w http.ResponseWriter, err error) {
	if errors.Is(err, projects.ErrNotFound) {
		writeError(w, http.StatusNotFound, "Project not found.")
		return
	}
	s.internalAPIError(w, err)
}

// formatBytes renders a byte count with binary units, e.g. "12.4 KB".
func formatBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit && exp < 4; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(n)/float64(div), "KMGTP"[exp])
}

// formatPercent renders a percentage with one decimal; tiny non-zero values
// show as "<0.1%" so they are not displayed as 0.0%.
func formatPercent(p float64) string {
	if p > 0 && p < 0.05 {
		return "<0.1%"
	}
	return fmt.Sprintf("%.1f%%", p)
}
