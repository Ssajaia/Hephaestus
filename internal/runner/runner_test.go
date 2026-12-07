package runner

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// TestHelperProcess is not a real test. Other tests execute the test binary
// with HEPH_HELPER set so it behaves like an external command, which works
// identically on Linux, macOS and Windows.
func TestHelperProcess(t *testing.T) {
	mode := os.Getenv("HEPH_HELPER")
	if mode == "" {
		return
	}
	switch mode {
	case "pass":
		fmt.Println("ok  example/pkg  0.01s")
		os.Exit(0)
	case "fail":
		fmt.Println("--- FAIL: TestThing")
		fmt.Fprintln(os.Stderr, "assertion failed: want 2, got 3")
		os.Exit(3)
	case "pwd":
		wd, _ := os.Getwd()
		fmt.Print(wd)
		os.Exit(0)
	case "args":
		fmt.Print(strings.Join(helperArgs(), "|"))
		os.Exit(0)
	case "flood":
		os.Stdout.Write([]byte(strings.Repeat("x", 5000)))
		os.Exit(0)
	case "junit": // behaves like Maven: writes a report into the working dir
		os.MkdirAll("target/surefire-reports", 0o755)
		os.WriteFile("target/surefire-reports/TEST-x.xml", []byte(`<testsuite><testcase classname="X" name="ok"/><testcase classname="X" name="bad"><failure message="nope"/></testcase></testsuite>`), 0o644)
		fmt.Println("[ERROR] Tests run: 2, Failures: 1")
		os.Exit(1)
	case "lint": // behaves like go vet: issues on stderr, exit 1
		fmt.Fprintln(os.Stderr, "# example")
		fmt.Fprintln(os.Stderr, "./main.go:3:2: unreachable code")
		os.Exit(1)
	case "trivy": // behaves like trivy with --exit-code 1 and findings
		fmt.Println(`{"SchemaVersion":2,"Results":[{"Target":"go.sum","Vulnerabilities":[{"VulnerabilityID":"CVE-2024-1","PkgName":"golang.org/x/net","InstalledVersion":"v0.1.0","FixedVersion":"v0.2.0","Severity":"HIGH"}]}]}`)
		os.Exit(1)
	case "sleep":
		time.Sleep(time.Minute)
		os.Exit(0)
	}
	os.Exit(99)
}

// helperArgs returns the arguments after "--".
func helperArgs() []string {
	for i, a := range os.Args {
		if a == "--" {
			return os.Args[i+1:]
		}
	}
	return nil
}

// helper returns args that run this test binary in the given mode.
func helper(t *testing.T, mode string, extra ...string) []string {
	t.Helper()
	t.Setenv("HEPH_HELPER", mode)
	return append([]string{os.Args[0], "-test.run=^TestHelperProcess$", "--"}, extra...)
}

func run(t *testing.T, spec Spec) Result {
	t.Helper()
	res, err := Run(context.Background(), spec)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	return res
}

func TestRunPassed(t *testing.T) {
	res := run(t, Spec{Args: helper(t, "pass")})
	if res.Status != StatusPassed || res.ExitCode != 0 || !strings.Contains(res.Stdout, "ok  example/pkg") || res.Stderr != "" {
		t.Fatalf("got %+v", res)
	}
	if res.Duration <= 0 || res.StartedAt.IsZero() || res.Command == "" {
		t.Fatalf("missing metadata: %+v", res)
	}
}

func TestRunFailedCapturesBothStreams(t *testing.T) {
	res := run(t, Spec{Args: helper(t, "fail")})
	if res.Status != StatusFailed || res.ExitCode != 3 {
		t.Fatalf("status/exit = %s/%d", res.Status, res.ExitCode)
	}
	if !strings.Contains(res.Stdout, "--- FAIL: TestThing") || !strings.Contains(res.Stderr, "assertion failed") {
		t.Fatalf("streams = %q / %q", res.Stdout, res.Stderr)
	}
}

func TestRunUsesDirectory(t *testing.T) {
	dir := t.TempDir()
	res := run(t, Spec{Dir: dir, Args: helper(t, "pwd")})
	got, _ := filepath.EvalSymlinks(res.Stdout)
	want, _ := filepath.EvalSymlinks(dir)
	if got != want {
		t.Fatalf("ran in %q, want %q", res.Stdout, dir)
	}
}

func TestRunPassesArgumentsWithoutShell(t *testing.T) {
	res := run(t, Spec{Args: helper(t, "args", "a b", "$HOME", "|", ";rm")})
	if res.Stdout != "a b|$HOME|||;rm" {
		t.Fatalf("args interpreted by a shell? got %q", res.Stdout)
	}
}

func TestRunCommandNotFound(t *testing.T) {
	res := run(t, Spec{Args: []string{"heph-definitely-not-a-command-xyz"}})
	if res.Status != StatusError || res.ExitCode != -1 || !strings.Contains(res.Error, "not found") {
		t.Fatalf("got %+v", res)
	}
}

func TestRunMissingDirectory(t *testing.T) {
	res := run(t, Spec{Dir: filepath.Join(t.TempDir(), "gone"), Args: helper(t, "pass")})
	if res.Status != StatusError || res.Error == "" {
		t.Fatalf("got %+v", res)
	}
}

func TestRunTimeout(t *testing.T) {
	start := time.Now()
	res := run(t, Spec{Args: helper(t, "sleep"), Timeout: 300 * time.Millisecond})
	if res.Status != StatusTimedOut || !strings.Contains(res.Error, "timeout") {
		t.Fatalf("got %+v", res)
	}
	if time.Since(start) > 15*time.Second {
		t.Fatal("timeout did not stop the process promptly")
	}
}

func TestRunStopped(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(300*time.Millisecond, cancel)
	start := time.Now()
	res, err := Run(ctx, Spec{Args: helper(t, "sleep")})
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != StatusStopped || res.Error == "" {
		t.Fatalf("got %+v", res)
	}
	if time.Since(start) > 15*time.Second {
		t.Fatal("cancel did not stop the process promptly")
	}
}

func TestRunTruncatesOutput(t *testing.T) {
	res := run(t, Spec{Args: helper(t, "flood"), MaxOutput: 1000})
	if !res.Truncated || len(res.Stdout) != 1000 || res.Status != StatusPassed {
		t.Fatalf("truncated=%v len=%d status=%s", res.Truncated, len(res.Stdout), res.Status)
	}
}

func TestRunRejectsEmptySpec(t *testing.T) {
	if _, err := Run(context.Background(), Spec{}); err == nil {
		t.Fatal("expected error")
	}
}

func TestSplitArgs(t *testing.T) {
	cases := map[string][]string{
		"go test ./...":                   {"go", "test", "./..."},
		"  npm   run  test ":              {"npm", "run", "test"},
		`pytest -k "slow and not db"`:     {"pytest", "-k", "slow and not db"},
		`'C:\Program Files\x\run.exe' -v`: {`C:\Program Files\x\run.exe`, "-v"},
		`C:\tools\gotest.exe ./...`:       {`C:\tools\gotest.exe`, "./..."},
		`echo ""`:                         {"echo", ""},
		`a"b c"d`:                         {"ab cd"},
		"":                                nil,
	}
	for in, want := range cases {
		got, err := SplitArgs(in)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("SplitArgs(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	if _, err := SplitArgs(`go test "unterminated`); err == nil {
		t.Error("expected unterminated quote error")
	}
}

func TestJoinArgsRoundTrip(t *testing.T) {
	args := []string{"pytest", "-k", "slow and not db", `say "hi"`, ""}
	got, err := SplitArgs(JoinArgs(args))
	if err != nil || !reflect.DeepEqual(got, args) {
		t.Fatalf("round trip = %q, %v", got, err)
	}
}
