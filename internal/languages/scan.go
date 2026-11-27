package languages

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
)

// sniffSize is how many leading bytes are inspected to detect binary files.
const sniffSize = 8000

// Stat is the result for one language.
type Stat struct {
	Language string
	Bytes    int64
	Percent  float64
}

// Result is the outcome of scanning a directory.
type Result struct {
	Stats   []Stat // sorted by bytes, descending
	Files   int    // recognized source files counted
	Skipped int    // entries skipped: unreadable, binary or symlinks
}

// Scan walks root and measures recognized source files. It never follows
// symbolic links, never writes, and reads at most sniffSize bytes per file.
func Scan(ctx context.Context, root string) (Result, error) {
	info, err := os.Stat(root)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return Result{}, fmt.Errorf("project directory %q does not exist", root)
		}
		return Result{}, fmt.Errorf("cannot access project directory %q: %w", root, err)
	}
	if !info.IsDir() {
		return Result{}, fmt.Errorf("%q is not a directory", root)
	}

	totals := map[string]int64{}
	var res Result
	walkErr := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		if err != nil {
			if path == root {
				return err
			}
			res.Skipped++
			if d != nil && d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			if path != root && ExcludedDirs[d.Name()] {
				return fs.SkipDir
			}
			return nil
		}
		// WalkDir reports symlinks without following them; skip them so the
		// scan never leaves the project tree.
		if d.Type()&fs.ModeSymlink != 0 {
			res.Skipped++
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		lang, ok := Identify(path)
		if !ok {
			return nil
		}
		size, binary, err := inspect(path)
		if err != nil || binary {
			res.Skipped++
			return nil
		}
		totals[lang] += size
		res.Files++
		return nil
	})
	if walkErr != nil {
		return Result{}, walkErr
	}
	res.Stats = Compute(totals)
	return res, nil
}

// inspect returns the file size and whether its head contains a NUL byte.
func inspect(path string) (int64, bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, false, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return 0, false, err
	}
	buf := make([]byte, sniffSize)
	n, err := io.ReadFull(f, buf)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return 0, false, err
	}
	return info.Size(), bytes.IndexByte(buf[:n], 0) >= 0, nil
}

// Compute converts per-language byte totals into percentages of the total
// recognized bytes. Languages with zero bytes are dropped.
func Compute(totals map[string]int64) []Stat {
	var sum int64
	for _, b := range totals {
		sum += b
	}
	stats := make([]Stat, 0, len(totals))
	if sum == 0 {
		return stats
	}
	for lang, b := range totals {
		if b <= 0 {
			continue
		}
		stats = append(stats, Stat{Language: lang, Bytes: b, Percent: float64(b) * 100 / float64(sum)})
	}
	sort.Slice(stats, func(i, j int) bool {
		if stats[i].Bytes != stats[j].Bytes {
			return stats[i].Bytes > stats[j].Bytes
		}
		return stats[i].Language < stats[j].Language
	})
	return stats
}
