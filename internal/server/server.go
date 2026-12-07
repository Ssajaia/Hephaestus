// Package server wires HTTP routing, handlers and middleware.
package server

import (
	"context"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/ssajaia/hephaestus/internal/database"
	"github.com/ssajaia/hephaestus/internal/dockerscan"
	"github.com/ssajaia/hephaestus/internal/languages"
	"github.com/ssajaia/hephaestus/internal/projects"
	"github.com/ssajaia/hephaestus/internal/runner"
	"github.com/ssajaia/hephaestus/internal/stress"
	"github.com/ssajaia/hephaestus/web"
)

// Server serves the UI and REST API.
type Server struct {
	projects *projects.Service
	analyzer *languages.Analyzer
	runner   *runner.Service
	stress   *stress.Manager
	docker   *dockerscan.Manager
	pages    map[string]*template.Template
	log      *slog.Logger
	loopback bool
	handler  http.Handler
}

// New builds a Server. loopbackOnly enables Host-header checks that protect a
// locally bound instance against DNS-rebinding attacks.
func New(svc *projects.Service, analyzer *languages.Analyzer, runs *runner.Service, load *stress.Manager, scans *dockerscan.Manager, log *slog.Logger, loopbackOnly bool) (*Server, error) {
	pages, err := parseTemplates()
	if err != nil {
		return nil, err
	}
	s := &Server{projects: svc, analyzer: analyzer, runner: runs, stress: load, docker: scans, pages: pages, log: log, loopback: loopbackOnly}
	s.handler = s.routes()
	return s, nil
}

// ServeHTTP implements http.Handler.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) { s.handler.ServeHTTP(w, r) }

func (s *Server) routes() http.Handler {
	mux := http.NewServeMux()

	static, err := fs.Sub(web.FS, "static")
	if err != nil {
		panic(err) // embedded path is fixed at compile time
	}
	mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServerFS(static)))

	mux.HandleFunc("GET /{$}", s.handleDashboard)
	mux.HandleFunc("GET /projects", s.handleProjectsPage)
	mux.HandleFunc("GET /projects/{id}", s.handleProjectPage)

	mux.HandleFunc("GET /api/health", s.handleHealth)
	mux.HandleFunc("GET /api/projects", s.handleListProjects)
	mux.HandleFunc("POST /api/projects", s.handleCreateProject)
	mux.HandleFunc("GET /api/projects/{id}", s.handleGetProject)
	mux.HandleFunc("DELETE /api/projects/{id}", s.handleDeleteProject)
	mux.HandleFunc("GET /api/projects/{id}/languages", s.handleGetLanguages)
	mux.HandleFunc("POST /api/projects/{id}/languages/scan", s.handleScanLanguages)
	mux.HandleFunc("PUT /api/projects/{id}/commands/{kind}", s.handleSetCommand)
	mux.HandleFunc("POST /api/projects/{id}/runs/{kind}", s.handleRun)
	mux.HandleFunc("GET /api/projects/{id}/runs/{kind}", s.handleRunHistory)
	mux.HandleFunc("GET /api/projects/{id}/runs/{kind}/latest", s.handleLatestRun)
	mux.HandleFunc("GET /api/projects/{id}/runs/{kind}/status", s.handleRunStatus)
	mux.HandleFunc("POST /api/projects/{id}/runs/{kind}/stop", s.handleStopRun)
	mux.HandleFunc("GET /api/projects/{id}/runs/{kind}/{runId}", s.handleRunByID)
	mux.HandleFunc("GET /docker", s.handleDockerPage)
	mux.HandleFunc("GET /api/docker/status", s.handleDockerStatus)
	mux.HandleFunc("GET /api/docker/scans", s.handleDockerScans)
	mux.HandleFunc("POST /api/docker/scan-projects", s.handleDockerScanProjects)
	mux.HandleFunc("POST /api/docker/scan", s.handleDockerScan)
	mux.HandleFunc("POST /api/docker/stop", s.handleDockerStop)
	mux.HandleFunc("DELETE /api/docker/scans/{id}", s.handleDockerDelete)
	mux.HandleFunc("GET /api/projects/{id}/stress", s.handleStressStatus)
	mux.HandleFunc("POST /api/projects/{id}/stress", s.handleStartStress)
	mux.HandleFunc("POST /api/projects/{id}/stress/stop", s.handleStopStress)
	mux.HandleFunc("GET /api/projects/{id}/stress/runs", s.handleStressHistory)
	mux.HandleFunc("GET /api/projects/{id}/stress/runs/{runId}", s.handleStressRunByID)
	// Test-specific paths from v0.2.0, kept for compatibility.
	mux.HandleFunc("PUT /api/projects/{id}/test-command", withKind(database.RunKindTest, s.handleSetCommand))
	mux.HandleFunc("POST /api/projects/{id}/test-runs", withKind(database.RunKindTest, s.handleRun))
	mux.HandleFunc("GET /api/projects/{id}/test-runs/latest", withKind(database.RunKindTest, s.handleLatestRun))

	mux.HandleFunc("/", s.handleNotFound)

	return s.recoverer(s.logRequests(s.guard(mux)))
}

func parseTemplates() (map[string]*template.Template, error) {
	funcs := template.FuncMap{
		"statusLabel": statusLabel,
		"date":        formatDate,
		"bytes":       formatBytes,
		"percent":     formatPercent,
		"duration":    formatDuration,
		"sub":         func(a, b int) int { return a - b },
		"add": func(nums ...int) int {
			total := 0
			for _, n := range nums {
				total += n
			}
			return total
		},
	}
	pages := map[string]*template.Template{}
	for _, name := range []string{"dashboard", "projects", "project", "docker", "error"} {
		t, err := template.New("layout.html").Funcs(funcs).ParseFS(web.FS,
			"templates/layout.html", "templates/"+name+".html")
		if err != nil {
			return nil, fmt.Errorf("parse template %s: %w", name, err)
		}
		pages[name] = t
	}
	return pages, nil
}

// formatDate renders a time.Time or *time.Time in local time.
func formatDate(v any) string {
	switch t := v.(type) {
	case time.Time:
		return t.Local().Format("2006-01-02 15:04")
	case *time.Time:
		if t != nil {
			return t.Local().Format("2006-01-02 15:04")
		}
	}
	return "—"
}

// guard rejects requests with unexpected Host headers (DNS rebinding) and
// cross-origin state-changing requests (CSRF from other websites).
func (s *Server) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.loopback && !isLocalHost(r.Host) {
			http.Error(w, "forbidden host", http.StatusForbidden)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			if origin := r.Header.Get("Origin"); origin != "" {
				u, err := url.Parse(origin)
				if err != nil || u.Host != r.Host {
					writeError(w, http.StatusForbidden, "cross-origin request rejected")
					return
				}
			}
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'")
		next.ServeHTTP(w, r)
	})
}

func isLocalHost(hostport string) bool {
	host := hostport
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

func (s *Server) logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		if strings.HasPrefix(r.URL.Path, "/static/") {
			return
		}
		s.log.Debug("request", "method", r.Method, "path", r.URL.Path,
			"status", rec.status, "duration", time.Since(start))
	})
}

func (s *Server) recoverer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if v := recover(); v != nil {
				s.log.Error("panic in handler", "path", r.URL.Path, "panic", v)
				http.Error(w, "internal server error", http.StatusInternalServerError)
			}
		}()
		next.ServeHTTP(w, r)
	})
}

// Run serves on addr until ctx is cancelled, then shuts down gracefully.
func Run(ctx context.Context, addr string, h http.Handler, log *slog.Logger) error {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("listen on %s: %w (is another process using this port? try -port)", addr, err)
	}
	srv := &http.Server{
		Handler:           h,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	log.Info("Heph is running", "url", "http://"+ln.Addr().String())

	errCh := make(chan error, 1)
	go func() { errCh <- srv.Serve(ln) }()

	select {
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
	}
	log.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("graceful shutdown: %w", err)
	}
	return nil
}
