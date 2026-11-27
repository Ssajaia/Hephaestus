// Package languages detects programming languages in a project directory and
// computes a byte-based language breakdown.
package languages

import (
	"path/filepath"
	"strings"
)

// Language describes how files of one language are recognized and displayed.
type Language struct {
	Name       string
	Color      string   // hex color, based on GitHub Linguist where available
	Extensions []string // lower-case, including the dot
	Filenames  []string // exact base names, case-sensitive
}

// Definitions is the single source of truth for language identification.
// To support a new language, add an entry here.
var Definitions = []Language{
	{Name: "Go", Color: "#00ADD8", Extensions: []string{".go"}},
	{Name: "Rust", Color: "#DEA584", Extensions: []string{".rs"}},
	{Name: "Java", Color: "#B07219", Extensions: []string{".java"}},
	{Name: "Kotlin", Color: "#A97BFF", Extensions: []string{".kt", ".kts"}},
	{Name: "JavaScript", Color: "#F1E05A", Extensions: []string{".js", ".mjs", ".cjs", ".jsx"}},
	{Name: "TypeScript", Color: "#3178C6", Extensions: []string{".ts", ".tsx", ".mts", ".cts"}},
	{Name: "Python", Color: "#3572A5", Extensions: []string{".py", ".pyi", ".pyw"}},
	{Name: "C", Color: "#555555", Extensions: []string{".c", ".h"}},
	{Name: "C++", Color: "#F34B7D", Extensions: []string{".cpp", ".cc", ".cxx", ".c++", ".hpp", ".hh", ".hxx", ".h++", ".ipp"}},
	{Name: "C#", Color: "#178600", Extensions: []string{".cs", ".csx"}},
	{Name: "PHP", Color: "#4F5D95", Extensions: []string{".php"}},
	{Name: "Ruby", Color: "#701516", Extensions: []string{".rb", ".rake", ".gemspec"}, Filenames: []string{"Rakefile", "Gemfile"}},
	{Name: "Swift", Color: "#F05138", Extensions: []string{".swift"}},
	{Name: "Dart", Color: "#00B4AB", Extensions: []string{".dart"}},
	{Name: "HTML", Color: "#E34C26", Extensions: []string{".html", ".htm"}},
	{Name: "CSS", Color: "#663399", Extensions: []string{".css"}},
	{Name: "SCSS", Color: "#C6538C", Extensions: []string{".scss"}},
	{Name: "Shell", Color: "#89E051", Extensions: []string{".sh", ".bash", ".zsh", ".ksh"}},
	{Name: "PowerShell", Color: "#2B5EA7", Extensions: []string{".ps1", ".psm1", ".psd1"}},
	{Name: "SQL", Color: "#E38C00", Extensions: []string{".sql"}},
	{Name: "Lua", Color: "#2C2D72", Extensions: []string{".lua"}},
	{Name: "Markdown", Color: "#4A7BD0", Extensions: []string{".md", ".markdown"}},
	{Name: "Dockerfile", Color: "#384D54", Extensions: []string{".dockerfile"}, Filenames: []string{"Dockerfile", "Containerfile"}},
	{Name: "Makefile", Color: "#427819", Extensions: []string{".mk"}, Filenames: []string{"Makefile", "makefile", "GNUmakefile"}},
}

// ExcludedDirs lists directory names that are never scanned.
var ExcludedDirs = map[string]bool{
	".git":         true,
	"node_modules": true,
	"vendor":       true,
	"target":       true,
	"dist":         true,
	"build":        true,
	".venv":        true,
	"venv":         true,
	"__pycache__":  true,
	".idea":        true,
	".vscode":      true,
}

// UnknownColor is used for languages without a definition (e.g. removed ones
// still present in stored results).
const UnknownColor = "#8B949E"

var (
	byExt  = map[string]*Language{}
	byName = map[string]*Language{}
	byFile = map[string]*Language{}
)

func init() {
	for i := range Definitions {
		l := &Definitions[i]
		byName[l.Name] = l
		for _, e := range l.Extensions {
			if _, dup := byExt[e]; dup {
				panic("languages: duplicate extension " + e)
			}
			byExt[e] = l
		}
		for _, f := range l.Filenames {
			byFile[f] = l
		}
	}
}

// Identify returns the language of a file based on its base name.
func Identify(path string) (string, bool) {
	base := filepath.Base(path)
	if l, ok := byFile[base]; ok {
		return l.Name, true
	}
	// Dockerfile.dev, Dockerfile.prod, ...
	if strings.HasPrefix(base, "Dockerfile.") {
		return "Dockerfile", true
	}
	if l, ok := byExt[strings.ToLower(filepath.Ext(base))]; ok {
		return l.Name, true
	}
	return "", false
}

// Color returns the display color for a language name.
func Color(name string) string {
	if l, ok := byName[name]; ok {
		return l.Color
	}
	return UnknownColor
}
