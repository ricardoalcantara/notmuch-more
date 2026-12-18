package web

import (
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func newSyncServer(t *testing.T) (*Server, string) {
	t.Helper()
	dir := t.TempDir()
	s := newTestServer(t, Config{SyncDir: dir}, &fakeNM{threads: 1})
	s.now = func() time.Time { return time.Unix(1800000000, 0) }
	return s, dir
}

func sameOrigin(r *http.Request) { r.Header.Set("Origin", "http://mail.lan:8090") }
func wantJSON(r *http.Request)   { r.Header.Set("Accept", "application/json") }

func readStatus(t *testing.T, body string) syncStatus {
	t.Helper()
	var st syncStatus
	if err := json.Unmarshal([]byte(body), &st); err != nil {
		t.Fatalf("bad JSON %q: %v", body, err)
	}
	return st
}

func TestSyncButtonHiddenWithoutDir(t *testing.T) {
	s := newTestServer(t, Config{}, &fakeNM{threads: 1})
	if body := do(s.Handler(), "GET", "/").Body.String(); strings.Contains(body, `id="sync"`) {
		t.Error("sync button shown without MAILVIEW_SYNC_DIR")
	}
	if rec := do(s.Handler(), "POST", "/sync", sameOrigin); rec.Code != http.StatusNotFound {
		t.Errorf("POST /sync without dir = %d, want 404", rec.Code)
	}
}

func TestSyncButtonShownWithDir(t *testing.T) {
	s, _ := newSyncServer(t)
	body := do(s.Handler(), "GET", "/?q=from:ana").Body.String()
	for _, want := range []string{`id="sync"`, `action="/sync"`, `method="post"`, `name="back" value="/?q=from%3Aana"`} {
		if !strings.Contains(body, want) {
			t.Errorf("page lacks %s", want)
		}
	}
}

func TestSyncPostWritesRequest(t *testing.T) {
	s, dir := newSyncServer(t)
	rec := do(s.Handler(), "POST", "/sync", sameOrigin, wantJSON)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("POST /sync = %d: %s", rec.Code, rec.Body)
	}
	if st := readStatus(t, rec.Body.String()); st.Requested != 1800000000 || !st.Pending {
		t.Errorf("response = %+v", st)
	}
	b, err := os.ReadFile(filepath.Join(dir, "request"))
	if err != nil || string(b) != "requested=1800000000\n" {
		t.Errorf("request file = %q, %v", b, err)
	}
	if ents, _ := os.ReadDir(dir); len(ents) != 1 {
		t.Errorf("stray files in sync dir: %v", ents)
	}
}

func TestSyncPostRejectsCrossOrigin(t *testing.T) {
	s, dir := newSyncServer(t)
	for name, mod := range map[string]func(*http.Request){
		"other origin":       func(r *http.Request) { r.Header.Set("Origin", "http://evil.example") },
		"no origin":          func(r *http.Request) {},
		"cross-site no orig": func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") },
	} {
		if rec := do(s.Handler(), "POST", "/sync", mod); rec.Code != http.StatusForbidden {
			t.Errorf("%s: POST /sync = %d, want 403", name, rec.Code)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "request")); err == nil {
		t.Error("request written for a cross-origin POST")
	}
	if rec := do(s.Handler(), "POST", "/sync", func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "same-origin") }); rec.Code == http.StatusForbidden {
		t.Error("same-origin fetch without Origin rejected")
	}
}

// While a request waits for the host, more clicks don't rewrite it; once
// the host has taken it, the next click is a new request at once.
func TestSyncPostOneRequestAtATime(t *testing.T) {
	s, dir := newSyncServer(t)
	do(s.Handler(), "POST", "/sync", sameOrigin, wantJSON)
	s.now = func() time.Time { return time.Unix(1800000005, 0) }
	rec := do(s.Handler(), "POST", "/sync", sameOrigin, wantJSON)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("second POST = %d", rec.Code)
	}
	if st := readStatus(t, rec.Body.String()); st.Requested != 1800000000 || !st.Pending {
		t.Errorf("pending request rewritten: %+v", st)
	}
	// The host takes the request (a fast sync); a click 2 s later must count.
	os.Remove(filepath.Join(dir, "request"))
	s.now = func() time.Time { return time.Unix(1800000007, 0) }
	if st := readStatus(t, do(s.Handler(), "POST", "/sync", sameOrigin, wantJSON).Body.String()); st.Requested != 1800000007 || !st.Pending {
		t.Errorf("click after the host took the request was dropped: %+v", st)
	}
}

func TestSyncPostWithoutJSRedirects(t *testing.T) {
	s, _ := newSyncServer(t)
	for back, want := range map[string]string{
		"/?q=from%3Aana&t=0000000000000001": "/?q=from%3Aana&t=0000000000000001",
		"//evil.example/":                   "/",
		"https://evil.example/":             "/",
		"/\\evil.example":                   "/",
		"":                                  "/",
	} {
		rec := do(s.Handler(), "POST", "/sync", sameOrigin, func(r *http.Request) {
			r.Body = http.NoBody
			form := url.Values{"back": {back}}.Encode()
			r.Body = nopBody(form)
			r.ContentLength = int64(len(form))
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		})
		if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != want {
			t.Errorf("back=%q: %d Location %q, want 303 %q", back, rec.Code, rec.Header().Get("Location"), want)
		}
	}
}

func TestSyncStatus(t *testing.T) {
	s, dir := newSyncServer(t)
	os.WriteFile(filepath.Join(dir, "status"), []byte("started=1799999700\nfinished=1799999760\nresult=success\n"), 0o644)
	st := readStatus(t, do(s.Handler(), "GET", "/sync/status").Body.String())
	if st.Pending || st.Started != 1799999700 || st.Finished != 1799999760 || st.Result != "success" || st.Now != 1800000000 {
		t.Errorf("status = %+v", st)
	}
	os.WriteFile(filepath.Join(dir, "request"), []byte("requested=1799999990\n"), 0o644)
	if st := readStatus(t, do(s.Handler(), "GET", "/sync/status").Body.String()); !st.Pending || st.Requested != 1799999990 {
		t.Errorf("with request file: %+v", st)
	}
}

func TestSyncStatusIgnoresGarbage(t *testing.T) {
	s, dir := newSyncServer(t)
	os.WriteFile(filepath.Join(dir, "status"), []byte("started=abc\n<script>\nresult=<b>x</b>\n"+strings.Repeat("x", 10000)), 0o644)
	rec := do(s.Handler(), "GET", "/sync/status")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	if st := readStatus(t, rec.Body.String()); st.Started != 0 || st.Result != "" {
		t.Errorf("garbage accepted: %+v", st)
	}
}

func TestSyncLabel(t *testing.T) {
	for _, c := range []struct {
		status, want string
	}{
		{"", "Sync now"},
		{"started=1799999700\nfinished=1799999760\nresult=success\n", "Synced 4 min ago"},
		{"started=1799999990\nfinished=1799999995\nresult=success\n", "Synced just now"},
		{"started=1799990000\nfinished=1799990060\nresult=exit-code\n", "Last sync failed, 2 h ago"},
		{"started=1799999900\nfinished=1799999760\nresult=success\n", "Syncing…"},
	} {
		s, dir := newSyncServer(t)
		if c.status != "" {
			os.WriteFile(filepath.Join(dir, "status"), []byte(c.status), 0o644)
		}
		if got := s.syncInfo().Label; got != c.want {
			t.Errorf("status %q: label %q, want %q", c.status, got, c.want)
		}
	}
}

func TestLoadConfigSyncDir(t *testing.T) {
	t.Setenv("MAILVIEW_SYNC_DIR", "dev/sync")
	if got := LoadConfig().SyncDir; !filepath.IsAbs(got) || !strings.HasSuffix(got, "/dev/sync") {
		t.Errorf("SyncDir = %q", got)
	}
}

func nopBody(s string) io.ReadCloser { return io.NopCloser(strings.NewReader(s)) }
