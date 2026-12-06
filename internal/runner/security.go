package runner

import (
	"encoding/json"
	"path/filepath"
	"sort"
	"strings"

	"github.com/ssajaia/hephaestus/internal/database"
)

// ---- Security commands ----

// trivyCommand scans dependency lockfiles and source files for known
// vulnerabilities and secrets. --exit-code 1 makes findings fail the run;
// JSON output lets ParseTrivyJSON list them.
const trivyCommand = "trivy fs --scanners vuln,secret --exit-code 1 --format json --quiet ."

// securityMaxOutput allows large Trivy reports to be parsed. Only the first
// DefaultMaxOutput bytes are kept for display.
const securityMaxOutput = 32 << 20

// DetectSecurity returns suggested security scan commands. Trivy covers every
// ecosystem and comes first; the native audit tools follow as alternatives
// (their output is shown as-is).
func DetectSecurity(dir string) []Suggestion {
	has := func(name string) bool { return globAny(dir, name) }
	out := []Suggestion{{Tool: "trivy", Command: trivyCommand}}
	add := func(tool, cmd string) { out = append(out, Suggestion{Tool: tool, Command: cmd}) }

	if has("go.mod") {
		add("govulncheck", "govulncheck ./...")
	}
	switch {
	case has("pnpm-lock.yaml"):
		add("pnpm audit", "pnpm audit")
	case has("yarn.lock"):
		add("yarn audit", "yarn audit")
	case has("package-lock.json"), has("package.json"):
		add("npm audit", "npm audit")
	}
	if has("pyproject.toml") || has("requirements.txt") || has("setup.py") || has("Pipfile") {
		add("pip-audit", "pip-audit")
	}
	if has("Cargo.toml") {
		add("cargo audit", "cargo audit")
	}
	if has("composer.json") {
		add("composer audit", "composer audit")
	}
	if has("Gemfile.lock") {
		add("bundler-audit", "bundle audit check")
	}
	if has("*.sln") || has("*.csproj") || has("*.fsproj") {
		add("dotnet", "dotnet list package --vulnerable --include-transitive")
	}
	return out
}

// ---- Security output ----

// maxFindingsListed bounds the stored finding list; counts stay exact.
const maxFindingsListed = 1000

type trivyReport struct {
	Results []struct {
		Target          string `json:"Target"`
		Vulnerabilities []struct {
			VulnerabilityID  string `json:"VulnerabilityID"`
			PkgName          string `json:"PkgName"`
			InstalledVersion string `json:"InstalledVersion"`
			FixedVersion     string `json:"FixedVersion"`
			Severity         string `json:"Severity"`
			Title            string `json:"Title"`
			PrimaryURL       string `json:"PrimaryURL"`
		} `json:"Vulnerabilities"`
		Misconfigurations []struct {
			ID            string `json:"ID"`
			AVDID         string `json:"AVDID"`
			Title         string `json:"Title"`
			Resolution    string `json:"Resolution"`
			Severity      string `json:"Severity"`
			PrimaryURL    string `json:"PrimaryURL"`
			CauseMetadata struct {
				StartLine int `json:"StartLine"`
			} `json:"CauseMetadata"`
		} `json:"Misconfigurations"`
		Secrets []struct {
			RuleID    string `json:"RuleID"`
			Title     string `json:"Title"`
			Severity  string `json:"Severity"`
			StartLine int    `json:"StartLine"`
		} `json:"Secrets"`
	} `json:"Results"`
}

var severityRank = map[string]int{"critical": 0, "high": 1, "medium": 2, "low": 3, "unknown": 4}

// ParseTrivyJSON reads a Trivy JSON report. It returns nil if output is not
// one (another tool, an error message, or truncated output). Secret values
// are not copied.
func ParseTrivyJSON(output string) *database.SecuritySummary {
	return ParseTrivyReport(output, nil)
}

// ParseTrivyReport is ParseTrivyJSON limited to results whose target (a
// slash-separated path) keep accepts; a nil keep accepts all.
func ParseTrivyReport(output string, keep func(target string) bool) *database.SecuritySummary {
	output = strings.TrimSpace(output)
	if !strings.HasPrefix(output, "{") {
		return nil
	}
	var rep trivyReport
	if err := json.Unmarshal([]byte(output), &rep); err != nil {
		return nil
	}
	sum := &database.SecuritySummary{Findings: []database.SecurityFinding{}}
	add := func(f database.SecurityFinding) {
		f.Severity = strings.ToLower(f.Severity)
		switch f.Severity {
		case "critical":
			sum.Critical++
		case "high":
			sum.High++
		case "medium":
			sum.Medium++
		case "low":
			sum.Low++
		default:
			f.Severity = "unknown"
			sum.Unknown++
		}
		f.Target = filepath.ToSlash(f.Target)
		sum.Findings = append(sum.Findings, f)
	}
	for _, r := range rep.Results {
		if keep != nil && !keep(filepath.ToSlash(r.Target)) {
			continue
		}
		for _, v := range r.Vulnerabilities {
			add(database.SecurityFinding{
				Kind: database.FindingVulnerability, Severity: v.Severity, ID: v.VulnerabilityID,
				Title: v.Title, Target: r.Target, Package: v.PkgName,
				Installed: v.InstalledVersion, Fixed: v.FixedVersion, URL: v.PrimaryURL,
			})
		}
		for _, m := range r.Misconfigurations {
			id := m.AVDID
			if id == "" {
				id = m.ID
			}
			add(database.SecurityFinding{
				Kind: database.FindingMisconfig, Severity: m.Severity, ID: id, Title: m.Title,
				Target: r.Target, Line: m.CauseMetadata.StartLine, URL: m.PrimaryURL, Detail: m.Resolution,
			})
		}
		for _, s := range r.Secrets {
			add(database.SecurityFinding{
				Kind: database.FindingSecret, Severity: s.Severity, ID: s.RuleID,
				Title: s.Title, Target: r.Target, Line: s.StartLine,
			})
		}
	}
	sort.SliceStable(sum.Findings, func(i, j int) bool {
		a, b := sum.Findings[i], sum.Findings[j]
		if severityRank[a.Severity] != severityRank[b.Severity] {
			return severityRank[a.Severity] < severityRank[b.Severity]
		}
		if a.Target != b.Target {
			return a.Target < b.Target
		}
		return a.ID < b.ID
	})
	if len(sum.Findings) > maxFindingsListed {
		sum.Findings = sum.Findings[:maxFindingsListed]
	}
	return sum
}
