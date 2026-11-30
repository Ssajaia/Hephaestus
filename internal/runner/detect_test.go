package runner

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/ssajaia/hephaestus/internal/database"
)

func touch(t *testing.T, dir, name, content string) {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func commands(s []Suggestion) []string {
	out := make([]string, len(s))
	for i, x := range s {
		out[i] = x.Command
	}
	return out
}

func TestDetect(t *testing.T) {
	win := runtime.GOOS == "windows"
	mvnw, gradlew, py := "./mvnw -B test", "./gradlew test --console=plain", "python3 -m pytest -v"
	if win {
		mvnw, gradlew, py = `.\mvnw.cmd -B test`, `.\gradlew.bat test --console=plain`, "python -m pytest -v"
	}
	py2 := "python3"
	phpunitBin, phpunitCmd := "vendor/bin/phpunit", "vendor/bin/phpunit"
	if win {
		py2 = "python"
		phpunitBin, phpunitCmd = `vendor\bin\phpunit.bat`, `vendor\bin\phpunit.bat`
	}
	wrapper := map[bool]string{true: "mvnw.cmd", false: "mvnw"}[win]
	gwrapper := map[bool]string{true: "gradlew.bat", false: "gradlew"}[win]

	cases := []struct {
		name  string
		files map[string]string
		want  []string
	}{
		{"maven", map[string]string{"pom.xml": "<project/>"}, []string{"mvn -B test"}},
		{"maven wrapper wins", map[string]string{"pom.xml": "", wrapper: ""}, []string{mvnw}},
		{"gradle kts", map[string]string{"build.gradle.kts": ""}, []string{"gradle test --console=plain"}},
		{"gradle wrapper", map[string]string{"settings.gradle": "", gwrapper: ""}, []string{gradlew}},
		{"go", map[string]string{"go.mod": "module x"}, []string{"go test -v ./..."}},
		{"cargo", map[string]string{"Cargo.toml": ""}, []string{"cargo test"}},
		{"dotnet", map[string]string{"App.sln": ""}, []string{`dotnet test --logger "console;verbosity=normal"`}},
		{"npm real script", map[string]string{"package.json": `{"scripts":{"test":"jest"}}`}, []string{"npm test"}},
		{"npm placeholder", map[string]string{"package.json": `{"scripts":{"test":"echo \"Error: no test specified\" && exit 1"}}`}, nil},
		{"npm no scripts", map[string]string{"package.json": `{}`}, nil},
		{"pytest ini", map[string]string{"pytest.ini": ""}, []string{py}},
		{"pytest pyproject", map[string]string{"pyproject.toml": "[tool.pytest.ini_options]"}, []string{py}},
		{"pyproject without pytest", map[string]string{"pyproject.toml": "[project]"}, nil},
		{"multiple, java first", map[string]string{"go.mod": "", "pom.xml": ""}, []string{"mvn -B test", "go test -v ./..."}},
		{"yarn", map[string]string{"package.json": `{"scripts":{"test":"vitest"}}`, "yarn.lock": ""}, []string{"yarn test"}},
		{"pnpm", map[string]string{"package.json": `{"scripts":{"test":"vitest"}}`, "pnpm-lock.yaml": ""}, []string{"pnpm test"}},
		{"bun", map[string]string{"package.json": `{"scripts":{"test":"bun test"}}`, "bun.lock": ""}, []string{"bun run test"}},
		{"lockfile without test script", map[string]string{"package.json": `{}`, "yarn.lock": ""}, nil},
		{"deno", map[string]string{"deno.json": "{}"}, []string{"deno test"}},
		{"unittest", map[string]string{"requirements.txt": "", "tests/test_a.py": ""}, []string{py2 + " -m unittest discover -v -s tests"}},
		{"unittest test dir", map[string]string{"setup.py": "", "test/test_a.py": ""}, []string{py2 + " -m unittest discover -v -s test"}},
		{"python without tests", map[string]string{"requirements.txt": ""}, nil},
		{"pytest beats unittest", map[string]string{"pytest.ini": "", "tests/test_a.py": ""}, []string{py}},
		{"composer script", map[string]string{"composer.json": `{"scripts":{"test":"phpunit"}}`}, []string{"composer test"}},
		{"composer script list", map[string]string{"composer.json": `{"scripts":{"test":["@lint","phpunit"]}}`}, []string{"composer test"}},
		{"phpunit global", map[string]string{"phpunit.xml.dist": ""}, []string{"phpunit"}},
		{"phpunit vendor", map[string]string{"phpunit.xml": "", phpunitBin: ""}, []string{phpunitCmd}},
		{"rspec", map[string]string{".rspec": "", "Gemfile": ""}, []string{"bundle exec rspec --format documentation"}},
		{"rake", map[string]string{"Rakefile": ""}, []string{"rake test"}},
		{"swift", map[string]string{"Package.swift": ""}, []string{"swift test"}},
		{"dart", map[string]string{"pubspec.yaml": "name: x\n"}, []string{"dart test"}},
		{"flutter", map[string]string{"pubspec.yaml": "dependencies:\n  flutter:\n    sdk: flutter\n"}, []string{"flutter test"}},
		{"elixir", map[string]string{"mix.exs": ""}, []string{"mix test --trace"}},
		{"cmake", map[string]string{"CMakeLists.txt": ""}, []string{"ctest --test-dir build --output-on-failure"}},
		{"make test target", map[string]string{"Makefile": "build:\n\tgo build\ntest: build\n\tgo test\n"}, []string{"make test"}},
		{"make assignment only", map[string]string{"Makefile": "test := foo\nall:\n"}, nil},
		{"go with make", map[string]string{"go.mod": "", "Makefile": "test:\n\tgo test\n"}, []string{"go test -v ./...", "make test"}},
		{"plain java only", map[string]string{"src/Main.java": "class Main {}"}, nil},
		{"nested markers ignored", map[string]string{"sub/pom.xml": "", "sub/go.mod": ""}, nil},
		{"empty", nil, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			for n, content := range c.files {
				touch(t, dir, n, content)
			}
			got := commands(Detect(dir))
			if len(got) != len(c.want) {
				t.Fatalf("got %q, want %q", got, c.want)
			}
			for i := range got {
				if got[i] != c.want[i] {
					t.Fatalf("got %q, want %q", got, c.want)
				}
			}
		})
	}
}

const surefireReport = `<?xml version="1.0" encoding="UTF-8"?>
<testsuite name="com.example.CalcTest" tests="4" failures="1" errors="1" skipped="1">
  <properties><property name="java.version" value="21"/></properties>
  <testcase classname="com.example.CalcTest" name="adds" time="0.01"/>
  <testcase classname="com.example.CalcTest" name="multiplies" time="0.02">
    <failure message="expected: &lt;6&gt; but was: &lt;5&gt;" type="org.opentest4j.AssertionFailedError">stack trace</failure>
  </testcase>
  <testcase classname="com.example.CalcTest" name="divides" time="0.0">
    <error type="java.lang.ArithmeticException">/ by zero</error>
  </testcase>
  <testcase classname="com.example.CalcTest" name="later"><skipped/></testcase>
</testsuite>`

// testsuites root, as produced by TestNG or aggregated reports.
const gradleReport = `<testsuites><testsuite name="a"><testcase classname="A" name="one"/></testsuite>
<testsuite name="b"><testcase classname="B" name="two"/></testsuite></testsuites>`

func TestReadReports(t *testing.T) {
	dir := t.TempDir()
	start := SnapshotReports(dir)
	touch(t, dir, "target/surefire-reports/TEST-com.example.CalcTest.xml", surefireReport)
	touch(t, dir, "module-b/build/test-results/test/TEST-B.xml", gradleReport)
	touch(t, dir, "target/surefire-reports/TEST-broken.xml", "<testsuite><testcase") // malformed: ignored
	touch(t, dir, "target/surefire-reports/notes.txt", "x")

	sum := ReadReports(dir, start)
	if sum == nil {
		t.Fatal("no summary")
	}
	if sum.Total != 6 || sum.Passed != 3 || sum.Failed != 2 || sum.Skipped != 1 {
		t.Fatalf("counts = %+v", sum)
	}
	if len(sum.Failures) != 2 {
		t.Fatalf("failures = %+v", sum.Failures)
	}
	f := sum.Failures[0]
	if f.Class != "com.example.CalcTest" || f.Name != "multiplies" || f.Message != "expected: <6> but was: <5>" {
		t.Errorf("failure[0] = %+v", f)
	}
	if sum.Failures[1].Message != "java.lang.ArithmeticException" {
		t.Errorf("error without message should fall back to type: %+v", sum.Failures[1])
	}

	// Every test is listed, passed ones included, in report order.
	if len(sum.Cases) != 6 {
		t.Fatalf("cases = %+v", sum.Cases)
	}
	want := []struct{ name, status string }{
		{"adds", "passed"}, {"multiplies", "failed"}, {"divides", "failed"}, {"later", "skipped"},
	}
	for i, w := range want {
		c := sum.Cases[i]
		if c.Name != w.name || c.Status != w.status {
			t.Errorf("cases[%d] = %+v, want %s %s", i, c, w.name, w.status)
		}
	}
	if sum.Cases[0].Seconds != 0.01 || sum.Cases[1].Message != "expected: <6> but was: <5>" {
		t.Errorf("case details = %+v / %+v", sum.Cases[0], sum.Cases[1])
	}
}

func TestReadReportsIgnoresUnchangedReports(t *testing.T) {
	dir := t.TempDir()
	touch(t, dir, "target/surefire-reports/TEST-old.xml", surefireReport)
	before := SnapshotReports(dir)
	if sum := ReadReports(dir, before); sum != nil {
		t.Fatalf("unchanged report used: %+v", sum)
	}
	// The same file rewritten by a new run counts.
	later := time.Now().Add(time.Minute)
	os.Chtimes(filepath.Join(dir, "target/surefire-reports/TEST-old.xml"), later, later)
	if sum := ReadReports(dir, before); sum == nil || sum.Total != 4 {
		t.Fatalf("rewritten report not used: %+v", sum)
	}
}

func TestReadReportsNone(t *testing.T) {
	if sum := ReadReports(t.TempDir(), ReportSnapshot{}); sum != nil {
		t.Fatalf("got %+v", sum)
	}
}

func TestDetectLint(t *testing.T) {
	win := runtime.GOOS == "windows"
	mvn, gradlew, phpstan := "./mvnw", "./gradlew", "vendor/bin/phpstan"
	mvnwFile, gradlewFile, phpstanFile := "mvnw", "gradlew", "vendor/bin/phpstan"
	if win {
		mvn, gradlew, phpstan = `.\mvnw.cmd`, `.\gradlew.bat`, `vendor\bin\phpstan.bat`
		mvnwFile, gradlewFile, phpstanFile = "mvnw.cmd", "gradlew.bat", `vendor\bin\phpstan.bat`
	}
	cases := []struct {
		name  string
		files map[string]string
		want  []string
	}{
		{"go", map[string]string{"go.mod": ""}, []string{"golangci-lint run", "go vet ./..."}},
		{"npm lint script", map[string]string{"package.json": `{"scripts":{"lint":"eslint ."}}`}, []string{"npm run lint"}},
		{"pnpm lint script", map[string]string{"package.json": `{"scripts":{"lint":"eslint ."}}`, "pnpm-lock.yaml": ""}, []string{"pnpm run lint"}},
		{"eslint config", map[string]string{"package.json": `{}`, "eslint.config.mjs": ""}, []string{"npx eslint ."}},
		{"legacy eslintrc", map[string]string{".eslintrc.json": "{}"}, []string{"npx eslint ."}},
		{"python", map[string]string{"pyproject.toml": ""}, []string{"ruff check . --output-format=concise"}},
		{"rust", map[string]string{"Cargo.toml": ""}, []string{"cargo clippy --message-format=short"}},
		{"maven checkstyle", map[string]string{"pom.xml": "<artifactId>maven-checkstyle-plugin</artifactId>"}, []string{"mvn -B checkstyle:check"}},
		{"maven pmd wrapper", map[string]string{"pom.xml": "<artifactId>maven-pmd-plugin</artifactId>", mvnwFile: ""}, []string{mvn + " -B pmd:check"}},
		{"maven without lint plugin", map[string]string{"pom.xml": "<project/>"}, nil},
		{"gradle checkstyle", map[string]string{"build.gradle.kts": "plugins { checkstyle }", gradlewFile: ""}, []string{gradlew + " check -x test --console=plain"}},
		{"dotnet", map[string]string{"App.csproj": ""}, []string{"dotnet format --verify-no-changes"}},
		{"phpstan vendor", map[string]string{"phpstan.neon": "", phpstanFile: ""}, []string{phpstan + " analyse --error-format=raw --no-progress"}},
		{"phpstan global", map[string]string{"phpstan.neon.dist": ""}, []string{"phpstan analyse --error-format=raw --no-progress"}},
		{"rubocop bundler", map[string]string{"Gemfile": ""}, []string{"bundle exec rubocop --format emacs"}},
		{"rubocop global", map[string]string{".rubocop.yml": ""}, []string{"rubocop --format emacs"}},
		{"shellcheck", map[string]string{"install.sh": "", "scripts/deploy.sh": "", "notes.txt": ""}, []string{"shellcheck -f gcc install.sh scripts/deploy.sh"}},
		{"nothing", map[string]string{"README.md": ""}, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			for n, content := range c.files {
				touch(t, dir, n, content)
			}
			got := commands(DetectLint(dir))
			if strings.Join(got, "\n") != strings.Join(c.want, "\n") {
				t.Fatalf("got %q, want %q", got, c.want)
			}
		})
	}
}

func TestParseLintOutputFormats(t *testing.T) {
	dir := t.TempDir()
	for _, f := range []string{"main.go", "app.py", "src/lib.rs", "src/index.js", "lib/x.rb", "run.sh", "src/A.java", "Program.cs", "src/Foo.php"} {
		touch(t, dir, f, "x")
	}
	abs := func(rel string) string { return filepath.Join(dir, filepath.FromSlash(rel)) }

	output := strings.Join([]string{
		"# example.com/calc", // go vet header: ignored
		"vet: ./main.go:4:2: fmt.Printf format %d has arg x of wrong type", // go vet
		"main.go:7:9: Error return value is not checked (errcheck)",        // golangci-lint
		"\tfmt.Println(x)", // source excerpt: ignored
		"app.py:1:8: F401 [*] `os` imported but unused",                                                     // ruff concise
		"src/lib.rs:2:9: warning: unused variable: `y`",                                                     // clippy short
		"warning: `calc` (lib) generated 1 warning",                                                         // no file: ignored
		abs("lib/x.rb") + ":1:1: C: [Correctable] Style/FrozenStringLiteralComment: Missing magic comment.", // rubocop emacs
		"run.sh:3:6: note: Double quote to prevent globbing. [SC2086]",                                      // shellcheck gcc
		"[WARN] " + abs("src/A.java") + ":[3,1] (javadoc) MissingJavadocType: Missing a Javadoc comment.",   // checkstyle
		abs("Program.cs") + "(10,5): warning IDE0055: Fix formatting [" + abs("App.csproj") + "]",           // dotnet format
		abs("src/Foo.php") + ":12:Call to an undefined method Foo::bar().",                                  // phpstan raw
		"",
		abs("src/index.js"), // eslint stylish
		"  3:7   error    'unused' is assigned a value but never used  no-unused-vars",
		"  9:1   warning  Unexpected console statement                no-console",
		"",
		"✖ 2 problems (1 error, 1 warning)",
		"[INFO] Tests run: 3, Failures: 0", // not an issue
		"missing.go:1:1: file that does not exist",                                      // not in project: ignored
		"\x1b[1mmain.go:20:1: \x1b[31mexported function Foo should have comment\x1b[0m", // ANSI colors
	}, "\n")

	sum := ParseLintOutput(dir, output)
	if sum == nil {
		t.Fatal("no issues parsed")
	}
	type key struct {
		file string
		line int
	}
	got := map[key]database.LintIssue{}
	for _, is := range sum.Issues {
		got[key{is.File, is.Line}] = is
	}
	want := []database.LintIssue{
		{File: "main.go", Line: 4, Column: 2, Severity: "warning", Message: "fmt.Printf format %d has arg x of wrong type"},
		{File: "main.go", Line: 7, Column: 9, Severity: "warning", Rule: "errcheck", Message: "Error return value is not checked"},
		{File: "main.go", Line: 20, Column: 1, Severity: "warning", Message: "exported function Foo should have comment"},
		{File: "app.py", Line: 1, Column: 8, Severity: "warning", Rule: "F401", Message: "[*] `os` imported but unused"},
		{File: "src/lib.rs", Line: 2, Column: 9, Severity: "warning", Message: "unused variable: `y`"},
		{File: "lib/x.rb", Line: 1, Column: 1, Severity: "info", Rule: "Style/FrozenStringLiteralComment", Message: "Missing magic comment."},
		{File: "run.sh", Line: 3, Column: 6, Severity: "info", Rule: "SC2086", Message: "Double quote to prevent globbing."},
		{File: "src/A.java", Line: 3, Column: 1, Severity: "warning", Rule: "MissingJavadocType", Message: "Missing a Javadoc comment."},
		{File: "Program.cs", Line: 10, Column: 5, Severity: "warning", Rule: "IDE0055", Message: "Fix formatting"},
		{File: "src/Foo.php", Line: 12, Severity: "warning", Message: "Call to an undefined method Foo::bar()."},
		{File: "src/index.js", Line: 3, Column: 7, Severity: "error", Rule: "no-unused-vars", Message: "'unused' is assigned a value but never used"},
		{File: "src/index.js", Line: 9, Column: 1, Severity: "warning", Rule: "no-console", Message: "Unexpected console statement"},
	}
	for _, w := range want {
		g, ok := got[key{w.File, w.Line}]
		if !ok {
			t.Errorf("missing issue %s:%d", w.File, w.Line)
			continue
		}
		if g != w {
			t.Errorf("issue %s:%d\n got  %+v\n want %+v", w.File, w.Line, g, w)
		}
	}
	if len(sum.Issues) != len(want) {
		t.Errorf("parsed %d issues, want %d: %+v", len(sum.Issues), len(want), sum.Issues)
	}
	if sum.Errors != 1 || sum.Infos != 2 || sum.Warnings != len(want)-3 {
		t.Errorf("counts = %d errors, %d warnings, %d infos", sum.Errors, sum.Warnings, sum.Infos)
	}
	// Sorted by file, then line.
	for i := 1; i < len(sum.Issues); i++ {
		a, b := sum.Issues[i-1], sum.Issues[i]
		if a.File > b.File || (a.File == b.File && a.Line > b.Line) {
			t.Fatalf("not sorted: %+v before %+v", a, b)
		}
	}
}

func TestParseLintOutputNoIssues(t *testing.T) {
	dir := t.TempDir()
	touch(t, dir, "main.go", "x")
	for _, out := range []string{"", "All checks passed!", "0 issues.", "[INFO] BUILD SUCCESS"} {
		if sum := ParseLintOutput(dir, out); sum != nil {
			t.Errorf("ParseLintOutput(%q) = %+v, want nil", out, sum)
		}
	}
}

func TestParseLintOutputDeduplicates(t *testing.T) {
	dir := t.TempDir()
	touch(t, dir, "main.go", "x")
	line := "main.go:1:1: same problem"
	sum := ParseLintOutput(dir, line+"\n"+line)
	if sum == nil || len(sum.Issues) != 1 || sum.Warnings != 1 {
		t.Fatalf("got %+v", sum)
	}
}
