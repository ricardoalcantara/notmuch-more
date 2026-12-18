// Package nm runs the notmuch CLI. It is the only code in this program that
// executes anything, and it only uses read-only notmuch subcommands.
package nm

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

// ErrBusy means the index was being written while we read it, twice in a row.
var ErrBusy = errors.New("notmuch: index busy")

// ExecError is a notmuch failure that is not a busy index.
type ExecError struct {
	Args   []string
	Stderr string
	Code   int
}

func (e *ExecError) Error() string {
	return fmt.Sprintf("notmuch %s: exit %d: %s", firstArg(e.Args), e.Code, e.Stderr)
}

func firstArg(a []string) string {
	if len(a) == 0 {
		return ""
	}
	return a[0]
}

// Runner executes notmuch with the given arguments.
type Runner interface {
	// Run returns stdout; stdin may be nil.
	Run(ctx context.Context, args []string, stdin io.Reader) ([]byte, error)
	// Stream copies stdout to w.
	Stream(ctx context.Context, args []string, w io.Writer) error
}

// CLI runs the real notmuch binary.
type CLI struct {
	Bin           string
	Timeout       time.Duration // per Run call
	StreamTimeout time.Duration // per Stream call
	RetryDelay    time.Duration
	sem           chan struct{}
}

// NewCLI returns a runner allowing at most maxConcurrent notmuch processes.
func NewCLI(bin string, maxConcurrent int) *CLI {
	if maxConcurrent < 1 {
		maxConcurrent = 1
	}
	return &CLI{
		Bin:           bin,
		Timeout:       10 * time.Second,
		StreamTimeout: 120 * time.Second,
		RetryDelay:    250 * time.Millisecond,
		sem:           make(chan struct{}, maxConcurrent),
	}
}

// busyRe matches the errors notmuch prints when another process writes the index
// while we read it (Xapian DatabaseModifiedError) or holds a lock.
var busyRe = regexp.MustCompile(`(?i)DatabaseModifiedError|revision being read has been discarded|reopen\(\)|unable to get write lock|database lock|write lock`)

// parseErrRe matches a query syntax error ("A Xapian exception occurred
// parsing query: ..."), which is the user's to fix.
var parseErrRe = regexp.MustCompile(`(?i)parsing query`)

// queryEchoRe matches the line where notmuch repeats the query; it is user
// text and must not be classified.
var queryEchoRe = regexp.MustCompile(`(?m)^Query string was:.*$`)

const maxStderr = 4096

type capped struct{ bytes.Buffer }

func (c *capped) Write(p []byte) (int, error) {
	if room := maxStderr - c.Len(); room > 0 {
		if len(p) > room {
			c.Buffer.Write(p[:room])
		} else {
			c.Buffer.Write(p)
		}
	}
	return len(p), nil
}

type countingWriter struct {
	w io.Writer
	n int64
}

func (c *countingWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	return n, err
}

// env is the child's whole environment: a fixed base plus NOTMUCH_*
// settings (NOTMUCH_CONFIG, NOTMUCH_PROFILE, the SSH wrapper's
// NOTMUCH_SSH_*). Nothing else, credentials included, is passed on.
func (c *CLI) env() []string {
	env := []string{"PATH=/usr/local/bin:/usr/bin:/bin", "HOME=/tmp", "LC_ALL=C.UTF-8"}
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "NOTMUCH_") {
			env = append(env, kv)
		}
	}
	return env
}

// once runs notmuch a single time.
func (c *CLI) once(ctx context.Context, timeout time.Duration, args []string, stdin []byte, stdout io.Writer) error {
	select {
	case c.sem <- struct{}{}:
		defer func() { <-c.sem }()
	case <-ctx.Done():
		return fmt.Errorf("notmuch: %w", ctx.Err())
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, c.Bin, args...)
	cmd.Env = c.env()
	cmd.Dir = "/"
	cmd.WaitDelay = time.Second
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	var stderr capped
	cmd.Stdout = stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err == nil {
		return nil
	}
	if ctx.Err() != nil {
		return fmt.Errorf("notmuch %s: %w", firstArg(args), ctx.Err())
	}
	ee := &ExecError{Args: args, Stderr: stderr.String(), Code: -1}
	var xe *exec.ExitError
	if errors.As(err, &xe) {
		ee.Code = xe.ExitCode()
	} else {
		ee.Stderr = err.Error()
	}
	return ee
}

// stderrOf returns the stderr of a failed run without the query echo.
func stderrOf(err error) (string, bool) {
	var ee *ExecError
	if !errors.As(err, &ee) {
		return "", false
	}
	return queryEchoRe.ReplaceAllString(ee.Stderr, ""), true
}

func isBusy(err error) bool {
	s, ok := stderrOf(err)
	return ok && busyRe.MatchString(s)
}

// classify turns a query syntax error into ErrBadQuery.
func classify(err error) error {
	if s, ok := stderrOf(err); ok && parseErrRe.MatchString(s) {
		return fmt.Errorf("%w: %v", ErrBadQuery, err)
	}
	return err
}

func (c *CLI) sleep(ctx context.Context) error {
	t := time.NewTimer(c.RetryDelay)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Run runs notmuch and returns its stdout. A busy index is retried once.
func (c *CLI) Run(ctx context.Context, args []string, stdin io.Reader) ([]byte, error) {
	var in []byte
	if stdin != nil {
		var err error
		if in, err = io.ReadAll(stdin); err != nil {
			return nil, err
		}
	}
	for attempt := 0; ; attempt++ {
		var out bytes.Buffer
		err := c.once(ctx, c.Timeout, args, in, &out)
		if err == nil {
			return out.Bytes(), nil
		}
		if !isBusy(err) {
			return nil, classify(err)
		}
		if attempt == 1 {
			return nil, fmt.Errorf("%w: %v", ErrBusy, err)
		}
		if err := c.sleep(ctx); err != nil {
			return nil, err
		}
	}
}

// Stream runs notmuch and copies stdout to w. A busy index is retried once,
// but only if nothing has been written to w yet.
func (c *CLI) Stream(ctx context.Context, args []string, w io.Writer) error {
	cw := &countingWriter{w: w}
	for attempt := 0; ; attempt++ {
		err := c.once(ctx, c.StreamTimeout, args, nil, cw)
		if err == nil {
			return nil
		}
		if !isBusy(err) || cw.n > 0 {
			return classify(err)
		}
		if attempt == 1 {
			return fmt.Errorf("%w: %v", ErrBusy, err)
		}
		if err := c.sleep(ctx); err != nil {
			return err
		}
	}
}
