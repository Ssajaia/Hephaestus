package runner

import (
	"encoding/json"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/ssajaia/hephaestus/internal/database"
)

// ---- Security commands ----

// trivyCommand scans dependency lockfiles and source files for known
// vulnerabilities and secrets. --exit-code 1 makes findings fail the run;
// JSON output lets ParseTrivyJSON list them.
const trivyCommand = "trivy fs --scanners vuln,secret --exit-code 1 --format json --quiet ."

// grypeCommand and osvCommand scan the project with Grype and OSV-Scanner.
// Both print JSON, which ParseSecurityOutput recognizes.
const (
	grypeCommand = "grype dir:. -o json"
	osvCommand   = "osv-scanner scan source -r --format json ."
)

// securityMaxOutput allows large Trivy reports to be parsed. Only the first
// DefaultMaxOutput bytes are kept for display.
const securityMaxOutput = 32 << 20

// DetectSecurity returns suggested security scan commands. Trivy, Grype and
// OSV-Scanner cover every ecosystem and their JSON output is listed as
// findings; the native audit tools follow as alternatives (output shown as-is).
func DetectSecurity(dir string) []Suggestion {
	has := func(name string) bool { return globAny(dir, name) }
	out := []Suggestion{
		{Tool: "trivy", Command: trivyCommand},
		{Tool: "grype", Command: grypeCommand},
		{Tool: "osv-scanner", Command: osvCommand},
	}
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

// ParseSecurityOutput reads the JSON report of Trivy, Grype or OSV-Scanner,
// detected from its top-level keys. dir is the scanned directory, used to
// shorten absolute paths. It returns nil for anything else.
func ParseSecurityOutput(output, dir string) *database.SecuritySummary {
	output = strings.TrimSpace(output)
	if !strings.HasPrefix(output, "{") {
		return nil
	}
	var top map[string]json.RawMessage // exact key matching, unlike structs
	if err := json.Unmarshal([]byte(output), &top); err != nil {
		return nil
	}
	has := func(k string) bool { _, ok := top[k]; return ok }
	switch {
	case has("matches"):
		return parseGrype(output)
	case has("results"):
		return parseOSV(output, dir)
	case has("Results"), has("SchemaVersion"):
		return ParseTrivyReport(output, nil)
	}
	return nil
}

// finish counts findings by severity and sorts them, most severe first.
func finish(findings []database.SecurityFinding) *database.SecuritySummary {
	sum := &database.SecuritySummary{Findings: findings}
	if sum.Findings == nil {
		sum.Findings = []database.SecurityFinding{}
	}
	for i := range sum.Findings {
		f := &sum.Findings[i]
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

type grypeReport struct {
	Matches []struct {
		Vulnerability struct {
			ID          string   `json:"id"`
			Severity    string   `json:"severity"`
			Description string   `json:"description"`
			DataSource  string   `json:"dataSource"`
			URLs        []string `json:"urls"`
			Fix         struct {
				Versions []string `json:"versions"`
			} `json:"fix"`
		} `json:"vulnerability"`
		Artifact struct {
			Name      string `json:"name"`
			Version   string `json:"version"`
			Locations []struct {
				Path string `json:"path"`
			} `json:"locations"`
		} `json:"artifact"`
	} `json:"matches"`
}

// parseGrype reads `grype -o json` output.
func parseGrype(output string) *database.SecuritySummary {
	var rep grypeReport
	if err := json.Unmarshal([]byte(output), &rep); err != nil {
		return nil
	}
	var findings []database.SecurityFinding
	for _, m := range rep.Matches {
		v := m.Vulnerability
		sev := strings.ToLower(v.Severity)
		if sev == "negligible" {
			sev = "low"
		}
		f := database.SecurityFinding{
			Kind: database.FindingVulnerability, Severity: sev, ID: v.ID, Title: shorten(v.Description, 200),
			Package: m.Artifact.Name, Installed: m.Artifact.Version, Fixed: strings.Join(v.Fix.Versions, ", "),
			URL: v.DataSource,
		}
		if f.URL == "" && len(v.URLs) > 0 {
			f.URL = v.URLs[0]
		}
		if len(m.Artifact.Locations) > 0 {
			f.Target = strings.TrimPrefix(m.Artifact.Locations[0].Path, "/")
		}
		findings = append(findings, f)
	}
	return finish(findings)
}

type osvReport struct {
	Results []struct {
		Source struct {
			Path string `json:"path"`
		} `json:"source"`
		Packages []struct {
			Package struct {
				Name    string `json:"name"`
				Version string `json:"version"`
			} `json:"package"`
			Vulnerabilities []struct {
				ID       string `json:"id"`
				Summary  string `json:"summary"`
				Affected []struct {
					Ranges []struct {
						Events []struct {
							Fixed string `json:"fixed"`
						} `json:"events"`
					} `json:"ranges"`
				} `json:"affected"`
			} `json:"vulnerabilities"`
			Groups []struct {
				IDs         []string `json:"ids"`
				MaxSeverity string   `json:"max_severity"`
			} `json:"groups"`
		} `json:"packages"`
	} `json:"results"`
}

// osvSeverity maps a CVSS base score to a severity.
func osvSeverity(score string) string {
	n, err := strconv.ParseFloat(strings.TrimSpace(score), 64)
	switch {
	case err != nil || n <= 0:
		return "unknown"
	case n >= 9:
		return "critical"
	case n >= 7:
		return "high"
	case n >= 4:
		return "medium"
	}
	return "low"
}

// parseOSV reads `osv-scanner --format json` output. Vulnerabilities that
// OSV groups as aliases of each other (a CVE and its GHSA) count once.
func parseOSV(output, dir string) *database.SecuritySummary {
	var rep osvReport
	if err := json.Unmarshal([]byte(output), &rep); err != nil {
		return nil
	}
	var findings []database.SecurityFinding
	for _, r := range rep.Results {
		target := filepath.ToSlash(r.Source.Path)
		if dir != "" {
			if rel, err := filepath.Rel(dir, r.Source.Path); err == nil && !strings.HasPrefix(rel, "..") {
				target = rel
			}
		}
		for _, p := range r.Packages {
			type vuln struct{ summary, fixed string }
			byID := map[string]vuln{}
			for _, v := range p.Vulnerabilities {
				fixed := ""
			ranges:
				for _, a := range v.Affected {
					for _, rg := range a.Ranges {
						for _, e := range rg.Events {
							if e.Fixed != "" {
								fixed = e.Fixed
								break ranges
							}
						}
					}
				}
				byID[v.ID] = vuln{v.Summary, fixed}
			}
			add := func(id, severity string) {
				v := byID[id]
				findings = append(findings, database.SecurityFinding{
					Kind: database.FindingVulnerability, Severity: severity, ID: id, Title: shorten(v.summary, 200),
					Target: target, Package: p.Package.Name, Installed: p.Package.Version, Fixed: v.fixed,
					URL: "https://osv.dev/" + id,
				})
			}
			if len(p.Groups) == 0 {
				for _, v := range p.Vulnerabilities {
					add(v.ID, "unknown")
				}
				continue
			}
			for _, g := range p.Groups {
				if len(g.IDs) > 0 {
					add(g.IDs[0], osvSeverity(g.MaxSeverity))
				}
			}
		}
	}
	return finish(findings)
}

func shorten(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > n {
		return s[:n] + "…"
	}
	return s
}
