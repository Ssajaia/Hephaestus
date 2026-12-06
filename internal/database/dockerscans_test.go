package database

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestDockerScans(t *testing.T) {
	ctx := context.Background()
	db, _ := openTemp(t)
	p, err := db.InsertProject(ctx, "p", "/x/p", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	sum := &SecuritySummary{High: 1, Findings: []SecurityFinding{{Kind: FindingVulnerability, Severity: "high", ID: "CVE-1"}}}
	save := func(kind, target string, pid *int64, summary *SecuritySummary) {
		t.Helper()
		s := DockerScan{Kind: kind, Target: target, Origin: "o", ProjectID: pid, Status: DockerScanOK, StartedAt: time.Now(), DurationMS: 5, Summary: summary}
		if summary == nil {
			s.Status, s.Error = DockerScanError, "boom"
		}
		if err := db.SaveDockerScan(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	save(DockerKindImage, "alpine:3", nil, sum)
	save(DockerKindDockerfile, "/x/p", &p.ID, &SecuritySummary{Findings: []SecurityFinding{}})
	save(DockerKindImage, "alpine:3", nil, nil) // replaces the first result

	list, err := db.ListDockerScans(ctx)
	if err != nil || len(list) != 2 {
		t.Fatalf("list = %+v, %v", list, err)
	}
	if list[0].Kind != DockerKindDockerfile || list[0].ProjectID == nil || *list[0].ProjectID != p.ID || list[0].Summary == nil {
		t.Fatalf("dockerfile scan = %+v", list[0])
	}
	if list[1].Target != "alpine:3" || list[1].Status != DockerScanError || list[1].Summary != nil || list[1].Error != "boom" {
		t.Fatalf("image scan not replaced: %+v", list[1])
	}

	if err := db.DeleteDockerScan(ctx, list[1].ID); err != nil {
		t.Fatal(err)
	}
	if err := db.DeleteDockerScan(ctx, list[1].ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second delete: %v", err)
	}
	// Removing the project removes the scans that belong to it.
	if err := db.DeleteProject(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	if list, _ = db.ListDockerScans(ctx); len(list) != 0 {
		t.Fatalf("scans left after project delete: %+v", list)
	}
}
