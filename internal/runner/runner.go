// Package runner executes external commands (tests today; linters and builds
// later) in a project directory and captures their results. It never uses a
// shell: commands are split into arguments and executed directly.
package runner

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// Result statuses.
const (
	StatusPassed   = "passed"    // exit code 0
	StatusFailed   = "failed"    // non-zero exit code
	StatusTimedOut = "timed_out" // killed after the timeout
	StatusError    = "error"     // could not be started
	StatusStopped  = "stopped"   // cancelled by the user or by shutdown
)

// Defaults for Spec fields left zero.
const (
	DefaultTimeout   = 10 * time.Minute
	DefaultMaxOutput = 1 << 20 // bytes kept per stream
)

// Spec describes one command execution.
type Spec struct {
	Dir       string
	Args      []string // Args[0] is the program
	Timeout   time.Duration
	MaxOutput int
}

// Result is the outcome of a completed execution.
type Result struct {
	Command   string        `json:"command"`
	Status    string        `json:"status"`
	ExitCode  int           `json:"exitCode"` // -1 if the process did not exit normally
	Duration  time.Duration `json:"duration"`
	Stdout    string        `json:"stdout"`
	Stderr    string        `json:"stderr"`
	Truncated bool          `json:"truncated"`
	Error     string        `json:"error,omitempty"` // why it could not run or was killed
	StartedAt time.Time     `json:"startedAt"`
}

// Run executes spec and waits for it to finish. It returns an error only for
// an invalid spec; execution problems are reported in Result.
func Run(ctx context.Context, spec Spec) (Result, error) {
	if len(spec.Args) == 0 || spec.Args[0] == "" {
		return Result{}, errors.New("no command given")
	}
	if spec.Timeout <= 0 {
		spec.Timeout = DefaultTimeout
	}
	if spec.MaxOutput <= 0 {
		spec.MaxOutput = DefaultMaxOutput
	}

	res := Result{Command: JoinArgs(spec.Args), ExitCode: -1, StartedAt: time.Now()}
	ctx, cancel := context.WithTimeout(ctx, spec.Timeout)
	defer cancel()

	stdout := &limitedBuffer{max: spec.MaxOutput}
	stderr := &limitedBuffer{max: spec.MaxOutput}
	cmd := exec.CommandContext(ctx, spec.Args[0], spec.Args[1:]...)
	cmd.Dir = spec.Dir
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	// If the process is killed but its children keep the pipes open, stop
	// waiting for them after this delay.
	cmd.WaitDelay = 5 * time.Second

	start := time.Now()
	err := cmd.Run()
	res.Duration = time.Since(start)
	res.Stdout, res.Stderr = stdout.String(), stderr.String()
	res.Truncated = stdout.truncated || stderr.truncated

	var exitErr *exec.ExitError
	switch {
	case ctx.Err() == context.DeadlineExceeded:
		res.Status = StatusTimedOut
		res.Error = fmt.Sprintf("killed after exceeding the %s timeout", spec.Timeout)
	case errors.Is(ctx.Err(), context.Canceled):
		// Checked before the exit code: a killed process may report any code.
		res.Status = StatusStopped
		res.Error = "stopped before it finished"
	case err == nil:
		res.Status, res.ExitCode = StatusPassed, 0
	case errors.As(err, &exitErr) && exitErr.ExitCode() >= 0:
		res.Status, res.ExitCode = StatusFailed, exitErr.ExitCode()
	default:
		res.Status = StatusError
		res.Error = startError(err, spec.Args[0])
	}
	return res, nil
}

func startError(err error, program string) string {
	if errors.Is(err, exec.ErrNotFound) {
		return fmt.Sprintf("command %q not found. Check that it is installed and on PATH.", program)
	}
	return err.Error()
}

// limitedBuffer keeps the first max bytes written and discards the rest.
type limitedBuffer struct {
	mu        sync.Mutex
	buf       bytes.Buffer
	max       int
	truncated bool
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if room := b.max - b.buf.Len(); room < len(p) {
		if room > 0 {
			b.buf.Write(p[:room])
		}
		b.truncated = true
		return len(p), nil // report success so the process is not blocked
	}
	return b.buf.Write(p)
}

func (b *limitedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return strings.ToValidUTF8(b.buf.String(), "�")
}

// SplitArgs splits a command line into arguments on whitespace. Single or
// double quotes group words containing spaces. There are no escape
// characters, so Windows paths with backslashes work unchanged. No shell
// features (pipes, redirects, variables, globs) are interpreted.
func SplitArgs(line string) ([]string, error) {
	var args []string
	var cur strings.Builder
	var quote rune
	inArg := false
	for _, r := range line {
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				cur.WriteRune(r)
			}
		case r == '"' || r == '\'':
			quote, inArg = r, true
		case r == ' ' || r == '\t' || r == '\n' || r == '\r':
			if inArg {
				args = append(args, cur.String())
				cur.Reset()
				inArg = false
			}
		default:
			cur.WriteRune(r)
			inArg = true
		}
	}
	if quote != 0 {
		return nil, fmt.Errorf("unterminated %c quote", quote)
	}
	if inArg {
		args = append(args, cur.String())
	}
	return args, nil
}

// JoinArgs renders arguments as a command line, quoting ones with spaces.
func JoinArgs(args []string) string {
	parts := make([]string, len(args))
	for i, a := range args {
		if a == "" || strings.ContainsAny(a, " \t") {
			q := `"`
			if strings.Contains(a, `"`) {
				q = "'"
			}
			a = q + a + q
		}
		parts[i] = a
	}
	return strings.Join(parts, " ")
}
