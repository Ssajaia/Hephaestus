package database

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestLanguageStatsLifecycle(t *testing.T) {
	ctx := context.Background()
	db, _ := openTemp(t)
	p, err := db.InsertProject(ctx, "p", "/x/p", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.GetLanguageAnalysis(ctx, p.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("before analysis err = %v", err)
	}

	if err := db.MarkAnalysisRunning(ctx, p.ID, time.Now()); err != nil {
		t.Fatal(err)
	}
	a, err := db.GetLanguageAnalysis(ctx, p.ID)
	if err != nil || a.Status != AnalysisRunning || a.AnalyzedAt != nil {
		t.Fatalf("running = %+v, %v", a, err)
	}

	first := []LanguageStat{{"Go", 300, 75}, {"HTML", 100, 25}}
	if err := db.SaveLanguageStats(ctx, p.ID, time.Now(), 2, 1, first); err != nil {
		t.Fatal(err)
	}
	second := []LanguageStat{{"Rust", 50, 100}}
	if err := db.SaveLanguageStats(ctx, p.ID, time.Now(), 1, 0, second); err != nil {
		t.Fatal(err)
	}
	a, err = db.GetLanguageAnalysis(ctx, p.ID)
	if err != nil || a.Status != AnalysisDone || a.AnalyzedAt == nil || len(a.Stats) != 1 || a.Stats[0] != second[0] || a.Files != 1 {
		t.Fatalf("after replace = %+v, %v", a, err)
	}

	// A failed rescan keeps the last successful results.
	if err := db.MarkAnalysisFailed(ctx, p.ID, "boom"); err != nil {
		t.Fatal(err)
	}
	a, _ = db.GetLanguageAnalysis(ctx, p.ID)
	if a.Status != AnalysisFailed || a.Error != "boom" || len(a.Stats) != 1 {
		t.Fatalf("after failure = %+v", a)
	}

	// Removing the project removes its statistics.
	if err := db.DeleteProject(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.GetLanguageAnalysis(ctx, p.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("stats not cascaded: %v", err)
	}
	var n int
	if err := db.sql.QueryRow("SELECT COUNT(*) FROM language_stats").Scan(&n); err != nil || n != 0 {
		t.Fatalf("orphan stats rows: %d, %v", n, err)
	}
}

func TestSaveStatsForRemovedProjectFails(t *testing.T) {
	db, _ := openTemp(t)
	if err := db.SaveLanguageStats(context.Background(), 999, time.Now(), 0, 0, []LanguageStat{{"Go", 1, 100}}); err == nil {
		t.Fatal("expected foreign key error")
	}
}
