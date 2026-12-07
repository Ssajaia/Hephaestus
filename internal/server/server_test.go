package server

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ssajaia/hephaestus/internal/database"
	"github.com/ssajaia/hephaestus/internal/dockerscan"
	"github.com/ssajaia/hephaestus/internal/languages"
	"github.com/ssajaia/hephaestus/internal/projects"
	"github.com/ssajaia/hephaestus/internal/runner"
	"github.com/ssajaia/hephaestus/internal/stress"
)

func newTestServer(t *testing.T) *Server {
	t.Helper()
	db, err := database.Open(filepath.Join(t.TempDir(), "heph.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	analyzer := languages.NewAnalyzer(db, log)
	t.Cleanup(analyzer.Close) // runs before db.Close
	load := stress.NewManager(db, log)
	t.Cleanup(load.Close)
	scans := dockerscan.NewManager(db, log)
	t.Cleanup(scans.Close)
	s, err := New(projects.NewService(db), analyzer, runner.NewService(db, 30*time.Second), load, scans, log, true)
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

func TestLanguageAnalysisFlow(t *testing.T) {
	s := newTestServer(t)
	dir, _ := filepath.EvalSymlinks(t.TempDir())
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte(strings.Repeat("x", 300)), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "style.css"), []byte(strings.Repeat("x", 100)), 0o644); err != nil {
		t.Fatal(err)
	}

	rec := do(t, s, "POST", "/api/projects", jsonPath(dir))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: %d", rec.Code)
	}
	var p projects.Project
	json.Unmarshal(rec.Body.Bytes(), &p)
	s.analyzer.Wait() // registration starts analysis automatically

	base := "/api/projects/" + jsonNum(p.ID)
	rec = do(t, s, "GET", base+"/languages", "")
	var res struct {
		Analyzed bool
		Status   string
		Stats    []struct {
			Language string
			Bytes    int64
			Percent  float64
		}
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("languages: %d %s", rec.Code, rec.Body)
	}
	if !res.Analyzed || res.Status != "done" || len(res.Stats) != 2 || res.Stats[0].Language != "Go" || res.Stats[0].Percent != 75 {
		t.Fatalf("languages = %+v", res)
	}

	page := do(t, s, "GET", "/projects/"+jsonNum(p.ID), "").Body.String()
	for _, want := range []string{"lang-bar", "#00ADD8", "75.0%", "300 B", "Last analyzed"} {
		if !strings.Contains(page, want) {
			t.Errorf("detail page missing %q", want)
		}
	}

	if rec := do(t, s, "POST", base+"/languages/scan", ""); rec.Code != http.StatusAccepted {
		t.Fatalf("rescan: %d", rec.Code)
	}
	s.analyzer.Wait()
	if rec := do(t, s, "POST", "/api/projects/999/languages/scan", ""); rec.Code != http.StatusNotFound {
		t.Errorf("rescan missing project: %d", rec.Code)
	}
	if rec := do(t, s, "GET", "/api/projects/999/languages", ""); rec.Code != http.StatusNotFound {
		t.Errorf("languages missing project: %d", rec.Code)
	}
}

func TestLanguageEmptyState(t *testing.T) {
	s := newTestServer(t)
	dir, _ := filepath.EvalSymlinks(t.TempDir())
	rec := do(t, s, "POST", "/api/projects", jsonPath(dir))
	var p projects.Project
	json.Unmarshal(rec.Body.Bytes(), &p)
	s.analyzer.Wait()
	page := do(t, s, "GET", "/projects/"+jsonNum(p.ID), "").Body.String()
	if !strings.Contains(page, "No supported source files found") || strings.Contains(page, "<svg class=\"lang-bar\"") {
		t.Fatal("empty state not rendered")
	}
}

func TestFormatHelpers(t *testing.T) {
	bytesCases := map[int64]string{0: "0 B", 1023: "1023 B", 1024: "1.0 KB", 1536: "1.5 KB", 5 << 20: "5.0 MB", 3 << 30: "3.0 GB"}
	for in, want := range bytesCases {
		if got := formatBytes(in); got != want {
			t.Errorf("formatBytes(%d) = %q, want %q", in, got, want)
		}
	}
	if formatPercent(65.43) != "65.4%" || formatPercent(0.01) != "<0.1%" || formatPercent(0) != "0.0%" {
		t.Error("formatPercent")
	}
}

// TestHelperProcess lets server tests use the test binary as a fake test command.
func TestHelperProcess(t *testing.T) {
	switch os.Getenv("HEPH_HELPER") {
	case "":
		return
	case "report":
		os.MkdirAll(filepath.Join("target", "surefire-reports"), 0o755)
		os.WriteFile(filepath.Join("target", "surefire-reports", "TEST-A.xml"),
			[]byte(`<testsuite><testcase classname="com.a.ATest" name="works"/><testcase classname="com.a.ATest" name="breaks"><failure message="expected 1"/></testcase></testsuite>`), 0o644)
		os.Exit(1)
	case "lint":
		fmt.Println("main.go:2:1: exported function Run should have comment (revive)")
		fmt.Println("main.go:5:9: Error return value is not checked (errcheck)")
		os.Exit(1)
	case "fail":
		fmt.Println("--- FAIL: TestX")
		fmt.Fprintln(os.Stderr, "boom <b>not html</b>")
		os.Exit(1)
	default:
		fmt.Println("PASS")
		os.Exit(0)
	}
}

// runAndWait starts a run (expects 202), waits for it to finish and returns
// the saved run as the latest-run endpoint reports it.
func runAndWait(t *testing.T, s *Server, base, kind string) *httptest.ResponseRecorder {
	t.Helper()
	if rec := do(t, s, "POST", base+"/runs/"+kind, ""); rec.Code != http.StatusAccepted {
		t.Fatalf("start %s: %d %s", kind, rec.Code, rec.Body)
	}
	deadline := time.Now().Add(20 * time.Second)
	for {
		rec := do(t, s, "GET", base+"/runs/"+kind+"/status", "")
		if !strings.Contains(rec.Body.String(), `"running":true`) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("run did not finish")
		}
		time.Sleep(20 * time.Millisecond)
	}
	return do(t, s, "GET", base+"/runs/"+kind+"/latest", "")
}

func TestTestRunFlow(t *testing.T) {
	s := newTestServer(t)
	dir, _ := filepath.EvalSymlinks(t.TempDir())
	rec := do(t, s, "POST", "/api/projects", jsonPath(dir))
	var p projects.Project
	json.Unmarshal(rec.Body.Bytes(), &p)
	s.analyzer.Wait()
	base := "/api/projects/" + jsonNum(p.ID)

	if rec := do(t, s, "POST", base+"/runs/test", ""); rec.Code != http.StatusBadRequest {
		t.Fatalf("run without command: %d", rec.Code)
	}
	if rec := do(t, s, "GET", base+"/runs/test/latest", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("latest before run: %d", rec.Code)
	}
	if rec := do(t, s, "PUT", base+"/commands/test", `{"command":"go test \"x"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid command: %d", rec.Code)
	}

	t.Setenv("HEPH_HELPER", "fail")
	cmd := runner.JoinArgs([]string{os.Args[0], "-test.run=^TestHelperProcess$"})
	body, _ := json.Marshal(map[string]string{"command": cmd})
	if rec := do(t, s, "PUT", base+"/commands/test", string(body)); rec.Code != http.StatusOK {
		t.Fatalf("set command: %d %s", rec.Code, rec.Body)
	}

	rec = runAndWait(t, s, base, "test")
	if rec.Code != http.StatusOK {
		t.Fatalf("run: %d %s", rec.Code, rec.Body)
	}
	var run struct {
		ID       int64
		Status   string
		ExitCode int
		Stdout   string
		Stderr   string
	}
	json.Unmarshal(rec.Body.Bytes(), &run)
	if run.Status != "failed" || run.ExitCode != 1 || !strings.Contains(run.Stdout, "--- FAIL: TestX") || !strings.Contains(run.Stderr, "boom") {
		t.Fatalf("run = %+v", run)
	}

	page := do(t, s, "GET", "/projects/"+jsonNum(p.ID), "").Body.String()
	for _, want := range []string{"console failed", "FAILED", "exit 1", "--- FAIL: TestX", "console-stderr", "boom &lt;b&gt;not html&lt;/b&gt;"} {
		if !strings.Contains(page, want) {
			t.Errorf("page missing %q", want)
		}
	}
	if strings.Contains(page, "<b>not html</b>") {
		t.Error("command output not escaped")
	}

	t.Setenv("HEPH_HELPER", "pass")
	rec = runAndWait(t, s, base, "test")
	json.Unmarshal(rec.Body.Bytes(), &run)
	if run.Status != "passed" || run.ExitCode != 0 {
		t.Fatalf("second run = %+v", run)
	}
	page = do(t, s, "GET", "/projects/"+jsonNum(p.ID), "").Body.String()
	if !strings.Contains(page, "console passed") || !strings.Contains(page, "PASSED") {
		t.Error("page does not show latest passing run")
	}

	if rec := do(t, s, "POST", "/api/projects/999/runs/test", ""); rec.Code != http.StatusNotFound {
		t.Errorf("missing project: %d", rec.Code)
	}
}

func TestRunTestsMissingDirectory(t *testing.T) {
	s := newTestServer(t)
	dir := filepath.Join(t.TempDir(), "proj")
	os.Mkdir(dir, 0o755)
	rec := do(t, s, "POST", "/api/projects", jsonPath(dir))
	var p projects.Project
	json.Unmarshal(rec.Body.Bytes(), &p)
	s.analyzer.Wait()
	base := "/api/projects/" + jsonNum(p.ID)
	do(t, s, "PUT", base+"/commands/test", `{"command":"go test ./..."}`)
	os.Remove(dir)
	if rec := do(t, s, "POST", base+"/runs/test", ""); rec.Code != http.StatusConflict {
		t.Fatalf("run with missing dir: %d %s", rec.Code, rec.Body)
	}
}

func TestFormatDuration(t *testing.T) {
	cases := map[int64]string{0: "0ms", 850: "850ms", 1000: "1.00s", 12345: "12.35s", 125000: "2m 05s"}
	for in, want := range cases {
		if got := formatDuration(in); got != want {
			t.Errorf("formatDuration(%d) = %q, want %q", in, got, want)
		}
	}
}

func TestDetectedCommandAndSummaryOnPage(t *testing.T) {
	s := newTestServer(t)
	dir, _ := filepath.EvalSymlinks(t.TempDir())
	os.WriteFile(filepath.Join(dir, "pom.xml"), []byte("<project/>"), 0o644)
	rec := do(t, s, "POST", "/api/projects", jsonPath(dir))
	var p projects.Project
	json.Unmarshal(rec.Body.Bytes(), &p)
	s.analyzer.Wait()

	page := do(t, s, "GET", "/projects/"+jsonNum(p.ID), "").Body.String()
	if !strings.Contains(page, `data-use-command="mvn -B test"`) || !strings.Contains(page, ">Maven<") {
		t.Fatal("detected Maven command not shown")
	}

	// Simulate a stored run with a summary.
	t.Setenv("HEPH_HELPER", "pass")
	body, _ := json.Marshal(map[string]string{"command": runner.JoinArgs([]string{os.Args[0], "-test.run=^TestHelperProcess$"})})
	do(t, s, "PUT", "/api/projects/"+jsonNum(p.ID)+"/commands/test", string(body))
	t.Setenv("HEPH_HELPER", "report") // fake test command writes a Surefire report
	runAndWait(t, s, "/api/projects/"+jsonNum(p.ID), "test")

	page = do(t, s, "GET", "/projects/"+jsonNum(p.ID), "").Body.String()
	for _, want := range []string{"2 tests", "1 passed", "1 failed", "com.a.ATest.breaks", "expected 1"} {
		if !strings.Contains(page, want) {
			t.Errorf("page missing %q", want)
		}
	}
}

func TestLintPanelFlow(t *testing.T) {
	s := newTestServer(t)
	dir, _ := filepath.EvalSymlinks(t.TempDir())
	os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module x\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n"), 0o644)
	rec := do(t, s, "POST", "/api/projects", jsonPath(dir))
	var p projects.Project
	json.Unmarshal(rec.Body.Bytes(), &p)
	s.analyzer.Wait()
	base := "/api/projects/" + jsonNum(p.ID)

	page := do(t, s, "GET", "/projects/"+jsonNum(p.ID), "").Body.String()
	for _, want := range []string{"Code quality", `data-kind="lint"`, `data-kind="test"`, `data-use-command="golangci-lint run"`, `data-use-command="go vet ./..."`, "Run checks"} {
		if !strings.Contains(page, want) {
			t.Errorf("page missing %q", want)
		}
	}

	if rec := do(t, s, "PUT", base+"/commands/bogus", `{"command":"x"}`); rec.Code != http.StatusNotFound {
		t.Errorf("unknown kind: %d", rec.Code)
	}
	if rec := do(t, s, "GET", base+"/runs/lint/latest", ""); rec.Code != http.StatusNotFound {
		t.Errorf("latest before run: %d", rec.Code)
	}

	t.Setenv("HEPH_HELPER", "lint")
	body, _ := json.Marshal(map[string]string{"command": runner.JoinArgs([]string{os.Args[0], "-test.run=^TestHelperProcess$"})})
	if rec := do(t, s, "PUT", base+"/commands/lint", string(body)); rec.Code != http.StatusOK {
		t.Fatalf("set lint command: %d %s", rec.Code, rec.Body)
	}
	rec = runAndWait(t, s, base, "lint")
	if rec.Code != http.StatusOK {
		t.Fatalf("run lint: %d %s", rec.Code, rec.Body)
	}
	var run struct {
		Kind string
		Lint struct {
			Warnings int
			Issues   []struct {
				File string
				Line int
				Rule string
			}
		}
	}
	json.Unmarshal(rec.Body.Bytes(), &run)
	if run.Kind != "lint" || run.Lint.Warnings != 2 || run.Lint.Issues[1].Rule != "errcheck" {
		t.Fatalf("run = %+v", run)
	}
	if rec := do(t, s, "GET", base+"/runs/lint/latest", ""); rec.Code != http.StatusOK {
		t.Errorf("latest lint: %d", rec.Code)
	}
	if rec := do(t, s, "GET", base+"/runs/test/latest", ""); rec.Code != http.StatusNotFound {
		t.Errorf("lint run reported as test run: %d", rec.Code)
	}

	page = do(t, s, "GET", "/projects/"+jsonNum(p.ID), "").Body.String()
	for _, want := range []string{"ISSUES FOUND", "2 warnings", "main.go:5:9", "Error return value is not checked", "issue-rule"} {
		if !strings.Contains(page, want) {
			t.Errorf("page missing %q", want)
		}
	}
}

func TestStressFlow(t *testing.T) {
	s := newTestServer(t)
	dir, _ := filepath.EvalSymlinks(t.TempDir())
	rec := do(t, s, "POST", "/api/projects", jsonPath(dir))
	var p projects.Project
	if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil {
		t.Fatal(err)
	}
	base := fmt.Sprintf("/api/projects/%d/stress", p.ID)

	if rec := do(t, s, "GET", base, ""); rec.Code != http.StatusNotFound {
		t.Fatalf("status before any test: %d", rec.Code)
	}
	if rec := do(t, s, "POST", base, `{"url":"https://example.com/"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("public target: %d %s", rec.Code, rec.Body)
	}
	if rec := do(t, s, "POST", base, `{"url":"http://localhost/","vus":500}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("too many VUs: %d", rec.Code)
	}
	if rec := do(t, s, "POST", base+"/stop", ""); rec.Code != http.StatusConflict {
		t.Fatalf("stop without test: %d", rec.Code)
	}

	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer target.Close()
	body := fmt.Sprintf(`{"url":%q,"vus":2,"durationS":5}`, target.URL)
	if rec := do(t, s, "POST", base, body); rec.Code != http.StatusAccepted {
		t.Fatalf("start: %d %s", rec.Code, rec.Body)
	}
	if rec := do(t, s, "POST", base, body); rec.Code != http.StatusConflict {
		t.Fatalf("second start: %d", rec.Code)
	}
	if rec := do(t, s, "GET", "/projects/"+fmt.Sprint(p.ID), ""); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `id="stress-panel"`) {
		t.Fatalf("project page: %d", rec.Code)
	}
	time.Sleep(200 * time.Millisecond)
	if rec := do(t, s, "POST", base+"/stop", ""); rec.Code != http.StatusNoContent {
		t.Fatalf("stop: %d %s", rec.Code, rec.Body)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		rec := do(t, s, "GET", base, "")
		var run struct {
			Status   string `json:"status"`
			Requests int64  `json:"requests"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &run); err != nil {
			t.Fatal(err)
		}
		if run.Status == database.StressStopped {
			if run.Requests == 0 {
				t.Fatal("no requests recorded")
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("status = %q after stop", run.Status)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestImageSetting(t *testing.T) {
	s := newTestServer(t)
	dir, _ := filepath.EvalSymlinks(t.TempDir())
	rec := do(t, s, "POST", "/api/projects", jsonPath(dir))
	var p projects.Project
	if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil {
		t.Fatal(err)
	}
	url := fmt.Sprintf("/api/projects/%d/commands/lint", p.ID)

	rec = do(t, s, "PUT", url, `{"command":"ruff check .","image":"ghcr.io/astral-sh/ruff:latest"}`)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"image":"ghcr.io/astral-sh/ruff:latest"`) {
		t.Fatalf("set image: %d %s", rec.Code, rec.Body)
	}
	// Omitting the image keeps it.
	rec = do(t, s, "PUT", url, `{"command":"ruff check src"}`)
	if !strings.Contains(rec.Body.String(), `"image":"ghcr.io/astral-sh/ruff:latest"`) {
		t.Fatalf("image dropped: %s", rec.Body)
	}
	// A bad image is rejected and changes nothing, including the command.
	if rec := do(t, s, "PUT", url, `{"command":"other","image":"--privileged"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad image: %d", rec.Code)
	}
	page := do(t, s, "GET", fmt.Sprintf("/projects/%d", p.ID), "").Body.String()
	if !strings.Contains(page, `value="ruff check src"`) || !strings.Contains(page, `value="ghcr.io/astral-sh/ruff:latest"`) {
		t.Fatal("project page does not show the stored command and image")
	}
	// An empty image switches back to running on the host.
	rec = do(t, s, "PUT", url, `{"command":"ruff check src","image":""}`)
	if !strings.Contains(rec.Body.String(), `"image":""`) {
		t.Fatalf("clear image: %s", rec.Body)
	}
}

func TestDockerPageAndAPI(t *testing.T) {
	s := newTestServer(t)
	page := do(t, s, "GET", "/docker", "")
	if page.Code != http.StatusOK {
		t.Fatalf("page: %d", page.Code)
	}
	for _, want := range []string{"data-docker-projects", "data-docker-open", "docker-scanner", `href="/docker"`, "docker-dialog"} {
		if !strings.Contains(page.Body.String(), want) {
			t.Errorf("page missing %q", want)
		}
	}
	if rec := do(t, s, "GET", "/api/docker/scans", ""); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"scans":[]`) {
		t.Fatalf("scans: %d %s", rec.Code, rec.Body)
	}
	if rec := do(t, s, "GET", "/api/docker/status", ""); !strings.Contains(rec.Body.String(), `"running":false`) {
		t.Fatalf("status: %s", rec.Body)
	}
	if rec := do(t, s, "POST", "/api/docker/stop", ""); rec.Code != http.StatusConflict {
		t.Fatalf("stop: %d", rec.Code)
	}
	if rec := do(t, s, "DELETE", "/api/docker/scans/99", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("delete: %d", rec.Code)
	}
	if rec := do(t, s, "DELETE", "/api/docker/scans/x", ""); rec.Code != http.StatusBadRequest {
		t.Fatalf("delete bad id: %d", rec.Code)
	}
	if rec := do(t, s, "POST", "/api/docker/scan", `{"kind":"image","target":"--privileged"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad image: %d", rec.Code)
	}
	if rec := do(t, s, "POST", "/api/docker/scan", `{"kind":"image","target":"nginx","scanner":"bogus"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad scanner: %d", rec.Code)
	}
	if rec := do(t, s, "POST", "/api/docker/scan-projects", `{"scanner":"bogus"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("scan-projects bad scanner: %d", rec.Code)
	}
	if rec := do(t, s, "POST", "/api/docker/scan", `{"kind":"image"`); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad json: %d", rec.Code)
	}
}

func TestRunHistoryStopAndByID(t *testing.T) {
	s := newTestServer(t)
	dir, _ := filepath.EvalSymlinks(t.TempDir())
	rec := do(t, s, "POST", "/api/projects", jsonPath(dir))
	var p projects.Project
	json.Unmarshal(rec.Body.Bytes(), &p)
	s.analyzer.Wait()
	base := "/api/projects/" + jsonNum(p.ID)

	if rec := do(t, s, "GET", base+"/runs/test/status", ""); !strings.Contains(rec.Body.String(), `"running":false`) {
		t.Fatalf("idle status: %s", rec.Body)
	}
	if rec := do(t, s, "POST", base+"/runs/test/stop", ""); rec.Code != http.StatusConflict {
		t.Fatalf("stop when idle: %d", rec.Code)
	}
	if rec := do(t, s, "GET", base+"/runs/bogus", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown kind: %d", rec.Code)
	}

	set := func(mode string) {
		t.Setenv("HEPH_HELPER", mode)
		body, _ := json.Marshal(map[string]string{"command": runner.JoinArgs([]string{os.Args[0], "-test.run=^TestHelperProcess$"})})
		if rec := do(t, s, "PUT", base+"/commands/test", string(body)); rec.Code != http.StatusOK {
			t.Fatalf("set command: %d %s", rec.Code, rec.Body)
		}
	}
	set("fail")
	runAndWait(t, s, base, "test")
	set("pass")
	runAndWait(t, s, base, "test")

	rec = do(t, s, "GET", base+"/runs/test", "")
	var hist struct {
		Runs []struct {
			ID     int64
			Status string
		}
	}
	json.Unmarshal(rec.Body.Bytes(), &hist)
	if rec.Code != 200 || len(hist.Runs) != 2 || hist.Runs[0].Status != "passed" || hist.Runs[1].Status != "failed" {
		t.Fatalf("history: %d %s", rec.Code, rec.Body)
	}
	old := hist.Runs[1].ID
	rec = do(t, s, "GET", fmt.Sprintf("%s/runs/test/%d", base, old), "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "--- FAIL: TestX") {
		t.Fatalf("by id: %d %s", rec.Code, rec.Body)
	}
	if rec := do(t, s, "GET", base+"/runs/test/99999", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("missing run: %d", rec.Code)
	}
	if rec := do(t, s, "GET", base+"/runs/test/latest", ""); rec.Code != 200 {
		t.Fatalf("latest: %d", rec.Code)
	}
	page := do(t, s, "GET", fmt.Sprintf("/projects/%d?test=%d", p.ID, old), "").Body.String()
	if !strings.Contains(page, "Showing an older run") || !strings.Contains(page, "--- FAIL: TestX") {
		t.Error("older run not shown")
	}

	// Start a long run and stop it.
	set("sleep")
	if rec := do(t, s, "POST", base+"/runs/test", ""); rec.Code != http.StatusAccepted {
		t.Fatalf("start: %d %s", rec.Code, rec.Body)
	}
	if rec := do(t, s, "POST", base+"/runs/test", ""); rec.Code != http.StatusConflict {
		t.Fatalf("second start: %d", rec.Code)
	}
	if rec := do(t, s, "POST", base+"/runs/test/stop", ""); rec.Code >= 300 {
		t.Fatalf("stop: %d %s", rec.Code, rec.Body)
	}
	rec = runAndWaitDone(t, s, base, "test")
	if !strings.Contains(rec.Body.String(), `"status":"stopped"`) {
		t.Fatalf("stopped run: %s", rec.Body)
	}
}

func runAndWaitDone(t *testing.T, s *Server, base, kind string) *httptest.ResponseRecorder {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for strings.Contains(do(t, s, "GET", base+"/runs/"+kind+"/status", "").Body.String(), `"running":true`) {
		if time.Now().After(deadline) {
			t.Fatal("run did not stop")
		}
		time.Sleep(20 * time.Millisecond)
	}
	return do(t, s, "GET", base+"/runs/"+kind+"/latest", "")
}

func TestStressHistoryEndpoints(t *testing.T) {
	s := newTestServer(t)
	dir, _ := filepath.EvalSymlinks(t.TempDir())
	rec := do(t, s, "POST", "/api/projects", jsonPath(dir))
	var p projects.Project
	json.Unmarshal(rec.Body.Bytes(), &p)
	base := fmt.Sprintf("/api/projects/%d/stress", p.ID)
	rec = do(t, s, "GET", base+"/runs", "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"runs"`) {
		t.Fatalf("empty history: %d %s", rec.Code, rec.Body)
	}
	if rec := do(t, s, "GET", base+"/runs/12345", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("missing run: %d", rec.Code)
	}
	if rec := do(t, s, "GET", "/api/projects/999/stress/runs", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("missing project: %d", rec.Code)
	}
}
