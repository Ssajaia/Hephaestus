package languages

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// writeFile creates path (relative to root) with size bytes of text.
func writeFile(t *testing.T, root, rel string, size int) {
	t.Helper()
	writeBytes(t, root, rel, []byte(strings.Repeat("a", size)))
}

func writeBytes(t *testing.T, root, rel string, data []byte) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func scan(t *testing.T, root string) Result {
	t.Helper()
	res, err := Scan(context.Background(), root)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	return res
}

func byLang(res Result) map[string]Stat {
	m := map[string]Stat{}
	for _, s := range res.Stats {
		m[s.Language] = s
	}
	return m
}

func TestScanMultipleLanguagesByBytes(t *testing.T) {
	root := t.TempDir()
	// One large Go file vs. many small JS files: bytes, not file counts, decide.
	writeFile(t, root, "main.go", 9000)
	for i := 0; i < 9; i++ {
		writeFile(t, root, "web/f"+string(rune('a'+i))+".js", 100)
	}
	writeFile(t, root, "web/index.html", 100)

	res := scan(t, root)
	m := byLang(res)
	if res.Files != 11 {
		t.Errorf("Files = %d, want 11", res.Files)
	}
	if m["Go"].Bytes != 9000 || m["JavaScript"].Bytes != 900 || m["HTML"].Bytes != 100 {
		t.Fatalf("bytes = %+v", m)
	}
	if math.Abs(m["Go"].Percent-90) > 1e-9 || math.Abs(m["JavaScript"].Percent-9) > 1e-9 || math.Abs(m["HTML"].Percent-1) > 1e-9 {
		t.Errorf("percentages = %+v", m)
	}
	if res.Stats[0].Language != "Go" || res.Stats[2].Language != "HTML" {
		t.Errorf("not sorted by size: %+v", res.Stats)
	}
}

func TestScanUnknownFilesExcludedFromTotal(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "main.go", 100)
	writeFile(t, root, "notes.txt", 100000)
	writeFile(t, root, "LICENSE", 5000)
	res := scan(t, root)
	if len(res.Stats) != 1 || res.Stats[0].Percent != 100 || res.Files != 1 {
		t.Fatalf("got %+v", res)
	}
}

func TestScanSkipsBinaryFiles(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "main.go", 100)
	writeBytes(t, root, "compiled.js", []byte("var a\x00\x01\x02 binary"))
	res := scan(t, root)
	m := byLang(res)
	if _, ok := m["JavaScript"]; ok || res.Skipped != 1 {
		t.Fatalf("binary file counted: %+v", res)
	}
}

func TestScanIgnoresExcludedDirectories(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "src/app.ts", 100)
	for dir := range ExcludedDirs {
		writeFile(t, root, dir+"/x.js", 1000)
		writeFile(t, root, "src/"+dir+"/nested.py", 1000)
	}
	res := scan(t, root)
	if len(res.Stats) != 1 || res.Stats[0].Language != "TypeScript" {
		t.Fatalf("excluded dirs scanned: %+v", res.Stats)
	}
}

func TestScanDirectoryNamesDoNotClassify(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "go/readme.txt", 100)
	writeFile(t, root, "python.d/data", 100)
	if res := scan(t, root); len(res.Stats) != 0 {
		t.Fatalf("classified by directory name: %+v", res.Stats)
	}
}

func TestScanEmptyProject(t *testing.T) {
	res := scan(t, t.TempDir())
	if len(res.Stats) != 0 || res.Files != 0 {
		t.Fatalf("got %+v", res)
	}
}

func TestScanMissingDirectory(t *testing.T) {
	if _, err := Scan(context.Background(), filepath.Join(t.TempDir(), "gone")); err == nil {
		t.Fatal("expected error for missing directory")
	}
}

func TestScanInaccessibleEntries(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("permission bits not enforced")
	}
	root := t.TempDir()
	writeFile(t, root, "ok.go", 100)
	writeFile(t, root, "secret.go", 500)
	writeFile(t, root, "locked/inner.go", 500)
	if err := os.Chmod(filepath.Join(root, "secret.go"), 0o000); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(root, "locked"), 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		os.Chmod(filepath.Join(root, "secret.go"), 0o644)
		os.Chmod(filepath.Join(root, "locked"), 0o755)
	})
	res := scan(t, root)
	if len(res.Stats) != 1 || res.Stats[0].Bytes != 100 || res.Skipped != 2 {
		t.Fatalf("got %+v", res)
	}
}

func TestScanDoesNotFollowSymlinks(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	writeFile(t, root, "main.go", 100)
	writeFile(t, outside, "big.py", 10000)
	writeFile(t, outside, "pkg/lib.rs", 10000)
	if err := os.Symlink(filepath.Join(outside, "big.py"), filepath.Join(root, "link.py")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if err := os.Symlink(filepath.Join(outside, "pkg"), filepath.Join(root, "pkg")); err != nil {
		t.Fatal(err)
	}
	res := scan(t, root)
	if len(res.Stats) != 1 || res.Stats[0].Language != "Go" {
		t.Fatalf("followed symlink: %+v", res.Stats)
	}
	if res.Skipped != 2 {
		t.Errorf("Skipped = %d, want 2", res.Skipped)
	}
}

func TestScanDoesNotModifyFiles(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "main.go", 100)
	before, _ := os.Stat(filepath.Join(root, "main.go"))
	scan(t, root)
	after, _ := os.Stat(filepath.Join(root, "main.go"))
	if !before.ModTime().Equal(after.ModTime()) || before.Size() != after.Size() {
		t.Fatal("file modified by scan")
	}
}

func TestScanCancelled(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "main.go", 10)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Scan(ctx, root); err == nil {
		t.Fatal("expected cancellation error")
	}
}
