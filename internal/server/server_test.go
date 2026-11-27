package server

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ssajaia/hephaestus/internal/database"
	"github.com/ssajaia/hephaestus/internal/projects"
)

func newTestServer(t *testing.T) *Server {
	t.Helper()
	db, err := database.Open(filepath.Join(t.TempDir(), "heph.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	s, err := New(projects.NewService(db), slog.New(slog.NewTextHandler(io.Discard, nil)), true)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func do(t *testing.T, h http.Handler, method, target, body string) *httptest.ResponseRecorder {
	t.Helper()
	var r io.Reader
	if body != "" {
		r = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, target, r)
	req.Host = "127.0.0.1:8080"
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func jsonPath(p string) string {
	b, _ := json.Marshal(map[string]string{"path": p})
	return string(b)
}

func TestProjectAPIFlow(t *testing.T) {
	s := newTestServer(t)
	dir, _ := filepath.EvalSymlinks(t.TempDir())

	rec := do(t, s, "POST", "/api/projects", jsonPath(dir))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	var p projects.Project
	if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil {
		t.Fatal(err)
	}

	if rec := do(t, s, "POST", "/api/projects", jsonPath(dir)); rec.Code != http.StatusConflict {
		t.Fatalf("duplicate: %d", rec.Code)
	}

	rec = do(t, s, "GET", "/api/projects", "")
	var list []projects.Project
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil || len(list) != 1 {
		t.Fatalf("list: %s %v", rec.Body, err)
	}

	id := "/api/projects/" + jsonNum(p.ID)
	if rec := do(t, s, "GET", id, ""); rec.Code != http.StatusOK {
		t.Fatalf("get: %d", rec.Code)
	}
	if rec := do(t, s, "GET", "/projects/"+jsonNum(p.ID), ""); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), dir) {
		t.Fatalf("detail page: %d", rec.Code)
	}
	if rec := do(t, s, "DELETE", id, ""); rec.Code != http.StatusNoContent {
		t.Fatalf("delete: %d", rec.Code)
	}
	if rec := do(t, s, "GET", id, ""); rec.Code != http.StatusNotFound {
		t.Fatalf("get after delete: %d", rec.Code)
	}
	if _, err := os.Stat(dir); err != nil {
		t.Fatalf("directory affected: %v", err)
	}
}

func jsonNum(n int64) string { b, _ := json.Marshal(n); return string(b) }

func TestCreateValidationErrors(t *testing.T) {
	s := newTestServer(t)
	cases := []struct {
		body string
		code int
	}{
		{jsonPath("relative/path"), http.StatusBadRequest},
		{jsonPath("/definitely/not/here/heph"), http.StatusBadRequest},
		{"not json", http.StatusBadRequest},
		{`{"path":"/x","extra":1}`, http.StatusBadRequest},
	}
	for _, c := range cases {
		rec := do(t, s, "POST", "/api/projects", c.body)
		if rec.Code != c.code {
			t.Errorf("body %q: code %d, want %d", c.body, rec.Code, c.code)
		}
		var e errorResponse
		if json.Unmarshal(rec.Body.Bytes(), &e) != nil || e.Error == "" {
			t.Errorf("body %q: missing error message: %s", c.body, rec.Body)
		}
	}
}

func TestCreateRequiresJSON(t *testing.T) {
	s := newTestServer(t)
	req := httptest.NewRequest("POST", "/api/projects", strings.NewReader("path=/tmp"))
	req.Host = "127.0.0.1:8080"
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("code %d", rec.Code)
	}
}

func TestInvalidIDs(t *testing.T) {
	s := newTestServer(t)
	for _, target := range []string{"/api/projects/abc", "/api/projects/0", "/api/projects/-1"} {
		if rec := do(t, s, "GET", target, ""); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: %d", target, rec.Code)
		}
	}
	if rec := do(t, s, "DELETE", "/api/projects/999", ""); rec.Code != http.StatusNotFound {
		t.Errorf("delete missing: %d", rec.Code)
	}
	if rec := do(t, s, "GET", "/projects/999", ""); rec.Code != http.StatusNotFound {
		t.Errorf("missing page: %d", rec.Code)
	}
}

func TestPagesRender(t *testing.T) {
	s := newTestServer(t)
	rec := do(t, s, "GET", "/", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "No projects registered") {
		t.Fatalf("dashboard: %d", rec.Code)
	}
	for _, p := range []string{"/projects", "/static/app.css", "/static/app.js", "/api/health"} {
		if rec := do(t, s, "GET", p, ""); rec.Code != http.StatusOK {
			t.Errorf("%s: %d", p, rec.Code)
		}
	}
	if rec := do(t, s, "GET", "/nope", ""); rec.Code != http.StatusNotFound {
		t.Errorf("unknown page: %d", rec.Code)
	}
}

func TestGuardRejectsForeignHostAndOrigin(t *testing.T) {
	s := newTestServer(t)
	req := httptest.NewRequest("GET", "/", nil)
	req.Host = "evil.example:8080"
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Errorf("foreign host: %d", rec.Code)
	}

	req = httptest.NewRequest("DELETE", "/api/projects/1", nil)
	req.Host = "127.0.0.1:8080"
	req.Header.Set("Origin", "http://evil.example")
	rec = httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Errorf("cross-origin delete: %d", rec.Code)
	}
}
