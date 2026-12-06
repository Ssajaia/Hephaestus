package runner

import (
	"context"
	"strings"
	"testing"

	"github.com/ssajaia/hephaestus/internal/database"
)

func TestDetectSecurity(t *testing.T) {
	dir := t.TempDir()
	if s := DetectSecurity(dir); len(s) != 1 || s[0].Tool != "trivy" {
		t.Fatalf("empty dir: %+v", s)
	}
	touch(t, dir, "go.mod", "module x")
	touch(t, dir, "yarn.lock", "")
	touch(t, dir, "package.json", "{}")
	touch(t, dir, "requirements.txt", "")
	touch(t, dir, "Cargo.toml", "")
	touch(t, dir, "composer.json", "{}")
	touch(t, dir, "Gemfile.lock", "")
	touch(t, dir, "app.csproj", "")
	var tools []string
	for _, s := range DetectSecurity(dir) {
		tools = append(tools, s.Tool)
	}
	want := "trivy,govulncheck,yarn audit,pip-audit,cargo audit,composer audit,bundler-audit,dotnet"
	if got := strings.Join(tools, ","); got != want {
		t.Fatalf("tools = %s\nwant    %s", got, want)
	}
}

// trivySample is trimmed real `trivy fs --format json` output.
const trivySample = `{
  "SchemaVersion": 2,
  "ArtifactName": ".",
  "ArtifactType": "filesystem",
  "Results": [
    {
      "Target": "package-lock.json",
      "Class": "lang-pkgs",
      "Type": "npm",
      "Vulnerabilities": [
        {"VulnerabilityID": "CVE-2021-23337", "PkgName": "lodash", "InstalledVersion": "4.17.20", "FixedVersion": "4.17.21",
         "Severity": "HIGH", "Title": "lodash: command injection via template", "PrimaryURL": "https://avd.aquasec.com/nvd/cve-2021-23337"},
        {"VulnerabilityID": "CVE-2020-28500", "PkgName": "lodash", "InstalledVersion": "4.17.20", "FixedVersion": "4.17.21",
         "Severity": "MEDIUM", "Title": "lodash: ReDoS via the toNumber, trim and trimEnd functions"},
        {"VulnerabilityID": "GHSA-xxxx", "PkgName": "left-pad", "InstalledVersion": "1.0.0", "Severity": "SOMETHING"}
      ]
    },
    {
      "Target": "config/.env",
      "Class": "secret",
      "Secrets": [
        {"RuleID": "aws-access-key-id", "Category": "AWS", "Severity": "CRITICAL", "Title": "AWS Access Key ID",
         "StartLine": 3, "EndLine": 3, "Match": "AWS_ACCESS_KEY_ID=********************"}
      ]
    },
    {"Target": "go.sum", "Class": "lang-pkgs", "Type": "gomod"}
  ]
}`

func TestParseTrivyJSON(t *testing.T) {
	sum := ParseTrivyJSON(trivySample)
	if sum == nil {
		t.Fatal("not parsed")
	}
	if sum.Critical != 1 || sum.High != 1 || sum.Medium != 1 || sum.Low != 0 || sum.Unknown != 1 || sum.Total() != 4 {
		t.Fatalf("counts = %+v", sum)
	}
	f := sum.Findings
	if f[0].Kind != database.FindingSecret || f[0].ID != "aws-access-key-id" || f[0].Line != 3 || f[0].Target != "config/.env" {
		t.Fatalf("first finding = %+v", f[0])
	}
	if f[1].ID != "CVE-2021-23337" || f[1].Package != "lodash" || f[1].Fixed != "4.17.21" || f[1].URL == "" {
		t.Fatalf("second finding = %+v", f[1])
	}
	if f[3].Severity != "unknown" {
		t.Fatalf("unknown severity = %+v", f[3])
	}
	for _, x := range f {
		if strings.Contains(x.Title+x.ID, "****") {
			t.Fatal("secret match copied")
		}
	}

	clean := ParseTrivyJSON(`{"SchemaVersion":2,"Results":[{"Target":"go.sum"}]}`)
	if clean == nil || clean.Total() != 0 || clean.Findings == nil {
		t.Fatalf("clean report = %+v", clean)
	}
	for _, bad := range []string{"", "No vulnerabilities found", `{"Results": [`, "2024-01-01T00:00:00Z FATAL error"} {
		if ParseTrivyJSON(bad) != nil {
			t.Errorf("%q parsed as a report", bad)
		}
	}
}

func TestServiceSecurityRun(t *testing.T) {
	s, _, p := newService(t)
	ctx := context.Background()
	if _, err := s.SetCommand(ctx, database.RunKindSecurity, p.ID, JoinArgs(helper(t, "trivy"))); err != nil {
		t.Fatal(err)
	}
	run, err := s.Run(ctx, database.RunKindSecurity, p.ID, p.Path)
	if err != nil {
		t.Fatal(err)
	}
	if run.Status != StatusFailed || run.Security == nil || run.Security.High != 1 || run.Lint != nil || run.Summary != nil {
		t.Fatalf("run = %+v", run)
	}
	latest, found, err := s.Latest(ctx, database.RunKindSecurity, p.ID)
	if err != nil || !found || latest.Security == nil || latest.Security.Findings[0].Package != "golang.org/x/net" {
		t.Fatalf("latest = %+v %v %v", latest, found, err)
	}
}

func TestParseTrivyReportMisconfigsAndFilter(t *testing.T) {
	const rep = `{"Results":[
	  {"Target":"Dockerfile","Misconfigurations":[
	    {"ID":"DS002","AVDID":"AVD-DS-0002","Title":"Image user should not be root","Resolution":"Add USER","Severity":"HIGH","PrimaryURL":"https://avd.aquasec.com/x","CauseMetadata":{"StartLine":7}}]},
	  {"Target":"deploy/main.tf","Misconfigurations":[{"ID":"AVD-AWS-1","Title":"tf","Severity":"CRITICAL"}]}]}`
	all := ParseTrivyJSON(rep)
	if all == nil || all.Total() != 2 || all.Findings[0].Severity != "critical" {
		t.Fatalf("all = %+v", all)
	}
	only := ParseTrivyReport(rep, func(target string) bool { return target == "Dockerfile" })
	if only.Total() != 1 || only.High != 1 {
		t.Fatalf("filtered = %+v", only)
	}
	f := only.Findings[0]
	if f.Kind != database.FindingMisconfig || f.ID != "AVD-DS-0002" || f.Line != 7 || f.Detail != "Add USER" || f.URL == "" {
		t.Fatalf("finding = %+v", f)
	}
}
