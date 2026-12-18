package nm

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeBin writes a shell script standing in for notmuch. The script can keep
// state in dir (e.g. a counter file) to fail a given number of times.
func fakeBin(t *testing.T, body string) (bin, dir string) {
	t.Helper()
	dir = t.TempDir()
	bin = filepath.Join(dir, "notmuch")
	script := "#!/bin/sh\nDIR=" + dir + "\n" + body + "\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return bin, dir
}

const modifiedMsg = "A Xapian exception occurred: The revision being read has been discarded - you should call Xapian::Database::reopen()"

// failNTimes fails with the Xapian "modified" error the first n calls, then prints ok.
func failNTimes(n int) string {
	return `c=$(cat $DIR/count 2>/dev/null || echo 0); c=$((c+1)); echo $c > $DIR/count
if [ $c -le ` + string(rune('0'+n)) + ` ]; then echo "` + modifiedMsg + `" >&2; exit 1; fi
printf 'ok:'; for a in "$@"; do printf '[%s]' "$a"; done`
}

func calls(t *testing.T, dir string) string {
	b, _ := os.ReadFile(filepath.Join(dir, "count"))
	return strings.TrimSpace(string(b))
}

func TestRunnerRetriesOnModified(t *testing.T) {
	bin, dir := fakeBin(t, failNTimes(1))
	c := NewCLI(bin, 2)
	c.RetryDelay = time.Millisecond
	out, err := c.Run(context.Background(), []string{"count", "--", "-foo"}, nil)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if string(out) != "ok:[count][--][-foo]" {
		t.Errorf("out = %q", out)
	}
	if calls(t, dir) != "2" {
		t.Errorf("calls = %s, want 2", calls(t, dir))
	}
}

func TestRunnerBusyAfterSecondFailure(t *testing.T) {
	bin, dir := fakeBin(t, failNTimes(5))
	c := NewCLI(bin, 2)
	c.RetryDelay = time.Millisecond
	_, err := c.Run(context.Background(), []string{"count", "--", "*"}, nil)
	if !errors.Is(err, ErrBusy) {
		t.Fatalf("err = %v, want ErrBusy", err)
	}
	if calls(t, dir) != "2" {
		t.Errorf("calls = %s, want exactly 2 (one retry)", calls(t, dir))
	}
}

func TestRunnerOtherErrorNotRetried(t *testing.T) {
	bin, dir := fakeBin(t, `c=$(cat $DIR/count 2>/dev/null || echo 0); echo $((c+1)) > $DIR/count; echo "Error: bad thing" >&2; exit 1`)
	c := NewCLI(bin, 2)
	_, err := c.Run(context.Background(), []string{"show", "--", "x"}, nil)
	var ee *ExecError
	if !errors.As(err, &ee) || !strings.Contains(ee.Stderr, "bad thing") || ee.Code != 1 {
		t.Fatalf("err = %#v", err)
	}
	if errors.Is(err, ErrBusy) {
		t.Error("plain error reported as busy")
	}
	if calls(t, dir) != "1" {
		t.Errorf("calls = %s, want 1", calls(t, dir))
	}
}

func TestRunnerTimeout(t *testing.T) {
	bin, _ := fakeBin(t, `exec sleep 5`)
	c := NewCLI(bin, 2)
	c.Timeout = 100 * time.Millisecond
	start := time.Now()
	_, err := c.Run(context.Background(), []string{"search", "--", "*"}, nil)
	if err == nil || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want deadline exceeded", err)
	}
	if time.Since(start) > time.Second {
		t.Errorf("took %v", time.Since(start))
	}
}

func TestRunnerStdinAndEnv(t *testing.T) {
	bin, _ := fakeBin(t, `cat; printf '|%s|%s' "$NOTMUCH_CONFIG" "$SECRET_THING"`)
	t.Setenv("SECRET_THING", "leak")
	t.Setenv("NOTMUCH_CONFIG", "/etc/notmuch-config")
	c := NewCLI(bin, 2)
	out, err := c.Run(context.Background(), []string{"count", "--batch"}, strings.NewReader("tag:a\n"))
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != "tag:a\n|/etc/notmuch-config|" {
		t.Errorf("out = %q (stdin not passed, or env leaked)", out)
	}
}

func TestStreamRetriesOnlyBeforeOutput(t *testing.T) {
	bin, dir := fakeBin(t, failNTimes(1))
	c := NewCLI(bin, 2)
	c.RetryDelay = time.Millisecond
	var buf bytes.Buffer
	if err := c.Stream(context.Background(), []string{"show", "--format=raw", "--", "id:x"}, &buf); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(buf.String(), "ok:") || calls(t, dir) != "2" {
		t.Errorf("buf = %q, calls = %s", buf.String(), calls(t, dir))
	}
}

func TestStreamErrorAfterOutputNotRetried(t *testing.T) {
	bin, dir := fakeBin(t, `c=$(cat $DIR/count 2>/dev/null || echo 0); echo $((c+1)) > $DIR/count; printf 'partial'; echo "`+modifiedMsg+`" >&2; exit 1`)
	c := NewCLI(bin, 2)
	c.RetryDelay = time.Millisecond
	var buf bytes.Buffer
	err := c.Stream(context.Background(), []string{"show", "--", "id:x"}, &buf)
	if err == nil {
		t.Fatal("expected error")
	}
	if calls(t, dir) != "1" || buf.String() != "partial" {
		t.Errorf("calls = %s, buf = %q; must not retry after writing", calls(t, dir), buf.String())
	}
}

// A query syntax error is the user's to fix: never retried, never "busy".
func TestRunnerParseErrorIsBadQuery(t *testing.T) {
	bin, dir := fakeBin(t, `c=$(cat $DIR/count 2>/dev/null || echo 0); echo $((c+1)) > $DIR/count
printf 'notmuch count: A Xapian exception occurred\nA Xapian exception occurred parsing query: Syntax: <expression> AND <expression>\nQuery string was: foo AND\n' >&2; exit 1`)
	c := NewCLI(bin, 2)
	c.RetryDelay = time.Millisecond
	_, err := c.Run(context.Background(), []string{"count", "--", "foo AND"}, nil)
	if !errors.Is(err, ErrBadQuery) || errors.Is(err, ErrBusy) {
		t.Fatalf("err = %v, want ErrBadQuery", err)
	}
	if calls(t, dir) != "1" {
		t.Errorf("calls = %s, want 1", calls(t, dir))
	}
}

// notmuch echoes the query on stderr; words in it must not look like "busy".
func TestRunnerQueryEchoNotBusy(t *testing.T) {
	bin, dir := fakeBin(t, `c=$(cat $DIR/count 2>/dev/null || echo 0); echo $((c+1)) > $DIR/count
printf 'Error: something else\nQuery string was: modified reopen() database lock\n' >&2; exit 1`)
	c := NewCLI(bin, 2)
	c.RetryDelay = time.Millisecond
	_, err := c.Run(context.Background(), []string{"count", "--", "modified"}, nil)
	if errors.Is(err, ErrBusy) || calls(t, dir) != "1" {
		t.Errorf("err = %v calls = %s: query echo treated as busy", err, calls(t, dir))
	}
}

// NOTMUCH_* settings (config, profile, the SSH wrapper's host) reach the
// child; nothing else from the app's environment does.
func TestRunnerPassesNotmuchEnv(t *testing.T) {
	t.Setenv("NOTMUCH_SSH_HOST", "user@box")
	t.Setenv("MAILVIEW_PASSWORD", "hunter2")
	bin, _ := fakeBin(t, `printf '%s|%s' "$NOTMUCH_SSH_HOST" "$MAILVIEW_PASSWORD"`)
	out, err := NewCLI(bin, 1).Run(context.Background(), []string{"count", "--", "*"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != "user@box|" {
		t.Errorf("child env = %q", out)
	}
}
