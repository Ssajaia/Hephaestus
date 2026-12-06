package dockerscan

import (
	"bufio"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/ssajaia/hephaestus/internal/languages"
	"github.com/ssajaia/hephaestus/internal/runner"
)

// Limits keeping one scan run bounded.
const (
	maxDockerfiles = 200 // Dockerfiles listed per directory
	maxImages      = 30  // distinct base images scanned per run
	maxLineBytes   = 1 << 20
)

// FindDockerfiles returns the slash-separated paths, relative to root, of the
// Dockerfiles under it. Dependency and build directories and symbolic links
// are skipped, like in the language scan.
func FindDockerfiles(root string) []string {
	var found []string
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if d != nil && d.IsDir() && path != root {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			if path != root && languages.ExcludedDirs[d.Name()] {
				return fs.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		if lang, ok := languages.Identify(path); ok && lang == "Dockerfile" {
			if rel, err := filepath.Rel(root, path); err == nil {
				found = append(found, filepath.ToSlash(rel))
			}
		}
		if len(found) >= maxDockerfiles {
			return fs.SkipAll
		}
		return nil
	})
	return found
}

// BaseImages returns the images a Dockerfile builds on, in order and without
// duplicates. It skips `scratch`, references to earlier build stages and
// images given through build arguments ($VAR), which cannot be resolved
// without building.
func BaseImages(path string) []string {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), maxLineBytes)

	var images []string
	seen := map[string]bool{}
	stages := map[string]bool{}
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 2 || !strings.EqualFold(fields[0], "FROM") {
			continue
		}
		i := 1
		for i < len(fields) && strings.HasPrefix(fields[i], "--") { // --platform=...
			i++
		}
		if i >= len(fields) {
			continue
		}
		img := fields[i]
		isStage := stages[strings.ToLower(img)]
		if i+2 < len(fields) && strings.EqualFold(fields[i+1], "AS") {
			stages[strings.ToLower(fields[i+2])] = true
		}
		if isStage || strings.EqualFold(img, "scratch") || strings.Contains(img, "$") ||
			!runner.ValidImage(img) || seen[img] {
			continue
		}
		seen[img] = true
		images = append(images, img)
	}
	return images
}
