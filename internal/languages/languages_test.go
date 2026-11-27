package languages

import (
	"math"
	"testing"
)

func TestIdentify(t *testing.T) {
	cases := map[string]string{
		"main.go": "Go", "lib.rs": "Rust", "A.java": "Java", "b.kt": "Kotlin", "build.gradle.kts": "Kotlin",
		"app.js": "JavaScript", "x.MJS": "JavaScript", "c.tsx": "TypeScript", "s.py": "Python",
		"m.c": "C", "m.h": "C", "m.cpp": "C++", "m.hpp": "C++", "p.cs": "C#", "i.php": "PHP",
		"r.rb": "Ruby", "Gemfile": "Ruby", "v.swift": "Swift", "w.dart": "Dart", "index.HTML": "HTML",
		"s.css": "CSS", "s.scss": "SCSS", "run.sh": "Shell", "x.ps1": "PowerShell", "q.sql": "SQL",
		"l.lua": "Lua", "README.md": "Markdown", "Dockerfile": "Dockerfile", "Dockerfile.dev": "Dockerfile",
		"Makefile": "Makefile", "rules.mk": "Makefile", "dir/sub/main.go": "Go",
	}
	for name, want := range cases {
		got, ok := Identify(name)
		if !ok || got != want {
			t.Errorf("Identify(%q) = %q, %v; want %q", name, got, ok, want)
		}
	}
	for _, name := range []string{"image.png", "data.bin", "LICENSE", "notes.txt", "noext", ".gitignore", "go.mod"} {
		if got, ok := Identify(name); ok {
			t.Errorf("Identify(%q) = %q, want unknown", name, got)
		}
	}
}

func TestEveryLanguageHasColor(t *testing.T) {
	for _, l := range Definitions {
		if Color(l.Name) == UnknownColor || len(l.Color) != 7 {
			t.Errorf("%s has invalid color %q", l.Name, l.Color)
		}
	}
	if Color("Nonexistent") != UnknownColor {
		t.Error("unknown language should get UnknownColor")
	}
}

func TestCompute(t *testing.T) {
	stats := Compute(map[string]int64{"Go": 654, "HTML": 201, "CSS": 105, "JavaScript": 40, "Empty": 0})
	want := []struct {
		lang string
		pct  float64
	}{{"Go", 65.4}, {"HTML", 20.1}, {"CSS", 10.5}, {"JavaScript", 4.0}}
	if len(stats) != len(want) {
		t.Fatalf("got %d stats: %+v", len(stats), stats)
	}
	sum := 0.0
	for i, w := range want {
		if stats[i].Language != w.lang || math.Abs(stats[i].Percent-w.pct) > 1e-9 {
			t.Errorf("stats[%d] = %+v, want %s %.1f", i, stats[i], w.lang, w.pct)
		}
		sum += stats[i].Percent
	}
	if math.Abs(sum-100) > 1e-9 {
		t.Errorf("sum = %v, want 100", sum)
	}
	if got := Compute(map[string]int64{}); len(got) != 0 {
		t.Errorf("empty input gave %+v", got)
	}
}
