package languages

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/ssajaia/hephaestus/internal/database"
)

func openDB(t *testing.T, path string) *database.DB {
	t.Helper()
	db, err := database.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	return db
}

func newAnalyzer(db *database.DB) *Analyzer {
	return NewAnalyzer(db, slog.New(slog.NewTextHandler(io.Discard, nil)))
}

func register(t *testing.T, db *database.DB, root string) database.Project {
	t.Helper()
	p, err := db.InsertProject(context.Background(), filepath.Base(root), root, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func result(t *testing.T, a *Analyzer, id int64) database.LanguageAnalysis {
	t.Helper()
	res, found, err := a.Result(context.Background(), id)
	if err != nil || !found {
		t.Fatalf("Result: found=%v err=%v", found, err)
	}
	return res
}

func TestAnalyzerPersistsAndRescans(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "heph.db")
	root := t.TempDir()
	writeFile(t, root, "main.go", 300)
	writeFile(t, root, "index.html", 100)

	db := openDB(t, dbPath)
	a := newAnalyzer(db)
	p := register(t, db, root)

	if _, found, _ := a.Result(context.Background(), p.ID); found {
		t.Fatal("result exists before analysis")
	}
	if started, err := a.Start(p.ID, root); err != nil || !started {
		t.Fatalf("Start = %v, %v", started, err)
	}
	a.Wait()
	res := result(t, a, p.ID)
	if res.Status != database.AnalysisDone || res.AnalyzedAt == nil || len(res.Stats) != 2 || res.Stats[0].Language != "Go" || res.Stats[0].Percent != 75 {
		t.Fatalf("first analysis = %+v", res)
	}
	first := *res.AnalyzedAt

	// Modify the project and rescan: results are replaced, not appended.
	writeFile(t, root, "main.go", 100)
	writeFile(t, root, "app.py", 800)
	time.Sleep(5 * time.Millisecond)
	if _, err := a.Start(p.ID, root); err != nil {
		t.Fatal(err)
	}
	a.Wait()
	res = result(t, a, p.ID)
	if len(res.Stats) != 3 || res.Stats[0].Language != "Python" || res.Stats[0].Bytes != 800 || res.Files != 3 {
		t.Fatalf("rescan = %+v", res.Stats)
	}
	if !res.AnalyzedAt.After(first) {
		t.Error("analysis timestamp not updated")
	}
	a.Close()
	db.Close()

	// Results survive a restart.
	db2 := openDB(t, dbPath)
	defer db2.Close()
	a2 := newAnalyzer(db2)
	defer a2.Close()
	res = result(t, a2, p.ID)
	if len(res.Stats) != 3 || res.Stats[0].Language != "Python" {
		t.Fatalf("after restart = %+v", res.Stats)
	}
}

func TestAnalyzerMissingDirectoryFails(t *testing.T) {
	db := openDB(t, filepath.Join(t.TempDir(), "heph.db"))
	defer db.Close()
	a := newAnalyzer(db)
	defer a.Close()
	missing := filepath.Join(t.TempDir(), "gone")
	p := register(t, db, missing)
	if _, err := a.Start(p.ID, missing); err != nil {
		t.Fatal(err)
	}
	a.Wait()
	res := result(t, a, p.ID)
	if res.Status != database.AnalysisFailed || res.Error == "" {
		t.Fatalf("got %+v", res)
	}
}

func TestAnalyzerIgnoresDuplicateStart(t *testing.T) {
	db := openDB(t, filepath.Join(t.TempDir(), "heph.db"))
	defer db.Close()
	a := newAnalyzer(db)
	defer a.Close()
	root := t.TempDir()
	p := register(t, db, root)

	// Hold the only scan slots so the first scan cannot finish yet.
	for i := 0; i < maxConcurrentScans; i++ {
		a.sem <- struct{}{}
	}
	if started, _ := a.Start(p.ID, root); !started {
		t.Fatal("first Start should start")
	}
	if started, _ := a.Start(p.ID, root); started {
		t.Fatal("second Start should be ignored while running")
	}
	if res := result(t, a, p.ID); res.Status != database.AnalysisRunning {
		t.Fatalf("status = %s, want running", res.Status)
	}
	for i := 0; i < maxConcurrentScans; i++ {
		<-a.sem
	}
	a.Wait()
	if a.Running(p.ID) {
		t.Fatal("still running after Wait")
	}
}

func TestAnalyzerResume(t *testing.T) {
	db := openDB(t, filepath.Join(t.TempDir(), "heph.db"))
	defer db.Close()
	ctx := context.Background()
	stuckRoot, newRoot := t.TempDir(), t.TempDir()
	writeFile(t, newRoot, "main.go", 10)
	stuck := register(t, db, stuckRoot)
	fresh := register(t, db, newRoot)
	if err := db.MarkAnalysisRunning(ctx, stuck.ID, time.Now()); err != nil {
		t.Fatal(err)
	}

	a := newAnalyzer(db)
	defer a.Close()
	if err := a.Resume(ctx); err != nil {
		t.Fatal(err)
	}
	a.Wait()
	if res := result(t, a, stuck.ID); res.Status != database.AnalysisFailed {
		t.Errorf("interrupted analysis status = %s", res.Status)
	}
	if res := result(t, a, fresh.ID); res.Status != database.AnalysisDone || len(res.Stats) != 1 {
		t.Errorf("unanalyzed project not analyzed: %+v", res)
	}
}
