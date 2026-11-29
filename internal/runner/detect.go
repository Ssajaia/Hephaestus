package runner

import (
	"encoding/json"
	"encoding/xml"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/ssajaia/hephaestus/internal/database"
)

// Suggestion is a test command inferred from files in the project root.
type Suggestion struct {
	Tool    string `json:"tool"`
	Command string `json:"command"`
}

// Detect inspects only the project root and returns suggested test commands,
// most specific first. It recognizes build tools, not test frameworks: the
// build tool runs whichever framework (JUnit, TestNG, pytest, ...) the
// project is configured with.
func Detect(dir string) []Suggestion {
	has := func(name string) bool {
		_, err := os.Stat(filepath.Join(dir, name))
		return err == nil
	}
	windows := runtime.GOOS == "windows"
	var out []Suggestion
	add := func(tool, cmd string) { out = append(out, Suggestion{Tool: tool, Command: cmd}) }

	switch {
	case windows && has("mvnw.cmd"):
		add("Maven (wrapper)", `.\mvnw.cmd -B test`)
	case !windows && has("mvnw"):
		add("Maven (wrapper)", "./mvnw -B test")
	case has("pom.xml"):
		add("Maven", "mvn -B test")
	}

	switch {
	case windows && has("gradlew.bat"):
		add("Gradle (wrapper)", `.\gradlew.bat test --console=plain`)
	case !windows && has("gradlew"):
		add("Gradle (wrapper)", "./gradlew test --console=plain")
	case has("build.gradle"), has("build.gradle.kts"), has("settings.gradle"), has("settings.gradle.kts"):
		add("Gradle", "gradle test --console=plain")
	}

	if has("go.mod") {
		add("Go", "go test -v ./...")
	}
	if has("Cargo.toml") {
		add("Cargo", "cargo test")
	}
	if globAny(dir, "*.sln", "*.csproj", "*.fsproj") {
		add(".NET", `dotnet test --logger "console;verbosity=normal"`)
	}
	if hasScript(filepath.Join(dir, "package.json"), "scripts", "test") {
		switch {
		case has("bun.lockb"), has("bun.lock"):
			add("Bun", "bun run test")
		case has("pnpm-lock.yaml"):
			add("pnpm", "pnpm test")
		case has("yarn.lock"):
			add("Yarn", "yarn test")
		default:
			add("npm", "npm test")
		}
	}
	if has("deno.json") || has("deno.jsonc") {
		add("Deno", "deno test")
	}

	py := "python3"
	if windows {
		py = "python"
	}
	switch {
	case has("pytest.ini") || has("conftest.py") || fileContains(dir, "pytest", "pyproject.toml", "setup.cfg", "tox.ini"):
		add("pytest", py+" -m pytest -v")
	case has("pyproject.toml") || has("setup.py") || has("setup.cfg") || has("requirements.txt"):
		// unittest is built in; suggest it only when a test folder exists.
		for _, d := range []string{"tests", "test"} {
			if isDir(filepath.Join(dir, d)) {
				add("unittest", py+" -m unittest discover -v -s "+d)
				break
			}
		}
	}

	switch {
	case hasScript(filepath.Join(dir, "composer.json"), "scripts", "test"):
		add("Composer", "composer test")
	case has("phpunit.xml") || has("phpunit.xml.dist"):
		switch {
		case windows && has(`vendor\bin\phpunit.bat`):
			add("PHPUnit", `vendor\bin\phpunit.bat`)
		case !windows && has("vendor/bin/phpunit"):
			add("PHPUnit", "vendor/bin/phpunit")
		default:
			add("PHPUnit", "phpunit")
		}
	}

	bundle := func(cmd string) string {
		if has("Gemfile") {
			return "bundle exec " + cmd
		}
		return cmd
	}
	switch {
	case has(".rspec"):
		add("RSpec", bundle("rspec --format documentation"))
	case has("Rakefile"):
		add("Rake", bundle("rake test"))
	}

	if has("Package.swift") {
		add("Swift", "swift test")
	}
	if has("pubspec.yaml") {
		if fileContains(dir, "sdk: flutter", "pubspec.yaml") {
			add("Flutter", "flutter test")
		} else {
			add("Dart", "dart test")
		}
	}
	if has("mix.exs") {
		add("Mix", "mix test --trace")
	}
	if has("CMakeLists.txt") {
		// Runs tests of an already configured and built project in ./build.
		add("CTest", "ctest --test-dir build --output-on-failure")
	}
	if hasMakeTest(dir) {
		add("Make", "make test")
	}
	return out
}

func globAny(dir string, patterns ...string) bool {
	for _, p := range patterns {
		if m, _ := filepath.Glob(filepath.Join(dir, p)); len(m) > 0 {
			return true
		}
	}
	return false
}

// fileContains reports whether any of the named root files contains substr.
// Files are small config files; anything over 1 MB is ignored.
func fileContains(dir, substr string, names ...string) bool {
	for _, n := range names {
		p := filepath.Join(dir, n)
		if info, err := os.Stat(p); err != nil || info.Size() > 1<<20 {
			continue
		}
		if b, err := os.ReadFile(p); err == nil && strings.Contains(string(b), substr) {
			return true
		}
	}
	return false
}

// hasScript reports whether a JSON manifest (package.json, composer.json)
// defines a real script under section.name, ignoring npm's generated
// "no test specified" placeholder.
func hasScript(path, section, name string) bool {
	info, err := os.Stat(path)
	if err != nil || info.Size() > 1<<20 {
		return false
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	var manifest map[string]json.RawMessage
	if json.Unmarshal(b, &manifest) != nil {
		return false
	}
	var scripts map[string]json.RawMessage
	if json.Unmarshal(manifest[section], &scripts) != nil {
		return false
	}
	raw, ok := scripts[name]
	if !ok {
		return false
	}
	// Composer allows a string or a list of commands.
	var script string
	if json.Unmarshal(raw, &script) != nil {
		var list []string
		if json.Unmarshal(raw, &list) != nil || len(list) == 0 {
			return false
		}
		script = strings.Join(list, " ")
	}
	script = strings.TrimSpace(script)
	return script != "" && !strings.Contains(script, "no test specified")
}

func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

// makeTestTarget matches a "test:" rule (but not a "test := value" assignment).
var makeTestTarget = regexp.MustCompile(`(?m)^test\s*:([^=]|$)`)

// hasMakeTest reports whether a root Makefile defines a test target.
func hasMakeTest(dir string) bool {
	for _, name := range []string{"Makefile", "makefile", "GNUmakefile"} {
		p := filepath.Join(dir, name)
		if info, err := os.Stat(p); err != nil || info.Size() > 1<<20 {
			continue
		}
		if b, err := os.ReadFile(p); err == nil && makeTestTarget.Match(b) {
			return true
		}
	}
	return false
}

// ---- Test reports ----
//
// Build tools write per-test results as JUnit XML, a common report format
// (not tied to the JUnit framework). Reading it gives a list of every test.

// reportGlobs are where Maven (Surefire) and Gradle write JUnit XML reports,
// in the root and in first-level modules. The format is the same whether the
// project uses JUnit 4, JUnit 5 or TestNG.
var reportGlobs = []string{
	"target/surefire-reports/TEST-*.xml",
	"*/target/surefire-reports/TEST-*.xml",
	"build/test-results/*/TEST-*.xml",
	"*/build/test-results/*/TEST-*.xml",
}

// maxFailuresListed bounds how many failing tests are stored per run.
const maxFailuresListed = 50

// maxCasesListed bounds how many individual test results are stored per run.
const maxCasesListed = 2000

// maxReportSize skips unexpectedly large report files.
const maxReportSize = 20 << 20

// ReportSnapshot records existing report files and their modification
// times, so reports left over from earlier runs can be told apart.
type ReportSnapshot map[string]time.Time

func reportFiles(dir string) []string {
	var out []string
	seen := map[string]bool{}
	for _, g := range reportGlobs {
		matches, _ := filepath.Glob(filepath.Join(dir, g))
		for _, p := range matches {
			if !seen[p] {
				seen[p] = true
				out = append(out, p)
			}
		}
	}
	return out
}

// SnapshotReports captures the report files present in dir before a run.
func SnapshotReports(dir string) ReportSnapshot {
	snap := ReportSnapshot{}
	for _, p := range reportFiles(dir) {
		if info, err := os.Lstat(p); err == nil {
			snap[p] = info.ModTime()
		}
	}
	return snap
}

// ReadReports parses JUnit XML reports in dir that are new or changed since
// before was taken. It returns nil if there are none.
func ReadReports(dir string, before ReportSnapshot) *database.TestSummary {
	var sum database.TestSummary
	found := false
	for _, path := range reportFiles(dir) {
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() || info.Size() > maxReportSize {
			continue
		}
		if prev, ok := before[path]; ok && prev.Equal(info.ModTime()) {
			continue // unchanged since before the run
		}
		if err := parseReport(path, &sum); err == nil {
			found = true
		}
	}
	if !found {
		return nil
	}
	return &sum
}

type junitCase struct {
	ClassName string        `xml:"classname,attr"`
	Name      string        `xml:"name,attr"`
	Time      string        `xml:"time,attr"`
	Failure   *junitProblem `xml:"failure"`
	Error     *junitProblem `xml:"error"`
	Skipped   *struct{}     `xml:"skipped"`
}

type junitProblem struct {
	Message string `xml:"message,attr"`
	Type    string `xml:"type,attr"`
}

// parseReport adds every <testcase> in the file to sum. Streaming over
// testcase elements handles both <testsuite> and <testsuites> roots.
func parseReport(path string, sum *database.TestSummary) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	dec := xml.NewDecoder(f)
	cases := 0
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		se, ok := tok.(xml.StartElement)
		if !ok || se.Name.Local != "testcase" {
			continue
		}
		var tc junitCase
		if err := dec.DecodeElement(&tc, &se); err != nil {
			return err
		}
		cases++
		sum.Total++
		c := database.TestCase{Class: tc.ClassName, Name: tc.Name, Status: database.CasePassed}
		c.Seconds, _ = strconv.ParseFloat(strings.ReplaceAll(tc.Time, ",", ""), 64)
		switch {
		case tc.Failure != nil:
			sum.Failed++
			c.Status, c.Message = database.CaseFailed, problemMessage(tc.Failure)
			addFailure(sum, tc, tc.Failure)
		case tc.Error != nil:
			sum.Failed++
			c.Status, c.Message = database.CaseFailed, problemMessage(tc.Error)
			addFailure(sum, tc, tc.Error)
		case tc.Skipped != nil:
			sum.Skipped++
			c.Status = database.CaseSkipped
		default:
			sum.Passed++
		}
		if len(sum.Cases) < maxCasesListed {
			sum.Cases = append(sum.Cases, c)
		}
	}
	if cases == 0 {
		return errors.New("no test cases")
	}
	return nil
}

func addFailure(sum *database.TestSummary, tc junitCase, p *junitProblem) {
	if len(sum.Failures) >= maxFailuresListed {
		return
	}
	sum.Failures = append(sum.Failures, database.TestFailure{Class: tc.ClassName, Name: tc.Name, Message: problemMessage(p)})
}

// problemMessage returns a short, valid-UTF-8 message for a failure or error.
func problemMessage(p *junitProblem) string {
	msg := strings.TrimSpace(p.Message)
	if msg == "" {
		msg = p.Type
	}
	if len(msg) > 500 {
		msg = msg[:500] + "…"
	}
	return strings.ToValidUTF8(msg, "\uFFFD")
}
