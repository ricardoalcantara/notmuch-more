package web

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ricardoalcantara/notmuch-more/internal/nm"
)

func newTestServer(t *testing.T, cfg Config, r nm.Runner) *Server {
	t.Helper()
	if cfg.MailRoot == "" {
		cfg.MailRoot = t.TempDir()
	}
	if cfg.Hosts == nil && cfg.Origin == "" {
		cfg.Hosts = []string{"mail.lan"} // the Host do() sends
	}
	s, err := NewServer(cfg, nm.NewClient(r))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func do(h http.Handler, method, target string, mod ...func(*http.Request)) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, nil)
	req.Host = "mail.lan:8090"
	for _, m := range mod {
		m(req)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func okHandler(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) }

func TestPageHeaders(t *testing.T) {
	s := newTestServer(t, Config{}, nil)
	s.handle("GET /test-page", kindPage, okHandler)
	rec := do(s.Handler(), "GET", "/test-page")
	h := rec.Header()
	csp := h.Get("Content-Security-Policy")
	for _, want := range []string{"default-src 'none'", "script-src 'self'", "frame-ancestors 'none'", "base-uri 'none'", "frame-src 'self'"} {
		if !strings.Contains(csp, want) {
			t.Errorf("page CSP missing %q: %s", want, csp)
		}
	}
	if strings.Contains(csp, "unsafe-inline") {
		t.Errorf("page CSP allows inline: %s", csp)
	}
	if h.Get("Referrer-Policy") != "no-referrer" || h.Get("X-Content-Type-Options") != "nosniff" || h.Get("X-Frame-Options") != "DENY" {
		t.Errorf("headers = %v", h)
	}
}

func TestDownloadHeaders(t *testing.T) {
	s := newTestServer(t, Config{}, nil)
	s.handle("GET /test-dl", kindDownload, okHandler)
	h := do(s.Handler(), "GET", "/test-dl").Header()
	if h.Get("Content-Security-Policy") != "default-src 'none'; sandbox" || h.Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("headers = %v", h)
	}
}

func TestAuthRequiredWhenSet(t *testing.T) {
	s := newTestServer(t, Config{User: "ric", Password: "s3cret"}, nil)
	s.handle("GET /test-page", kindPage, okHandler)
	h := s.Handler()
	rec := do(h, "GET", "/test-page")
	if rec.Code != http.StatusUnauthorized || !strings.HasPrefix(rec.Header().Get("WWW-Authenticate"), "Basic ") {
		t.Fatalf("no auth: code %d, %v", rec.Code, rec.Header())
	}
	if rec := do(h, "GET", "/test-page", func(r *http.Request) { r.SetBasicAuth("ric", "wrong") }); rec.Code != http.StatusUnauthorized {
		t.Errorf("wrong password: %d", rec.Code)
	}
	if rec := do(h, "GET", "/test-page", func(r *http.Request) { r.SetBasicAuth("ric", "s3cret") }); rec.Code != 200 {
		t.Errorf("right password: %d", rec.Code)
	}
}

func TestNoAuthWhenUnset(t *testing.T) {
	s := newTestServer(t, Config{}, nil)
	s.handle("GET /test-page", kindPage, okHandler)
	if rec := do(s.Handler(), "GET", "/test-page"); rec.Code != 200 {
		t.Errorf("code = %d", rec.Code)
	}
}

func TestAuthHalfConfiguredFails(t *testing.T) {
	for _, cfg := range []Config{{User: "a"}, {Password: "b"}} {
		if _, err := NewServer(cfg, nm.NewClient(nil)); err == nil {
			t.Errorf("config %+v accepted", cfg)
		}
	}
}

func TestSignedFrameBypassesAuthOnlyWithValidSig(t *testing.T) {
	s := newTestServer(t, Config{User: "ric", Password: "s3cret"}, nil)
	s.handle("GET /f/test/{x}", kindFrame, okHandler)
	h := s.Handler()
	good := s.signer.URL("/f/test/abc", s.now())
	if rec := do(h, "GET", good); rec.Code != 200 {
		t.Fatalf("valid signature: %d", rec.Code)
	}
	exp := s.now().Add(time.Hour).Unix()
	sig := s.signer.Sign("/f/test/abc", exp)
	bad := []string{
		"/f/test/abc", // unsigned
		"/f/test/abd?exp=" + strconv.FormatInt(exp, 10) + "&sig=" + sig,   // other path
		"/f/test/abc?exp=" + strconv.FormatInt(exp+1, 10) + "&sig=" + sig, // other expiry
		"/f/test/abc?exp=" + strconv.FormatInt(exp, 10) + "&sig=" + sig[:len(sig)-2] + "AA",
		"/f/test/abc?exp=" + strconv.FormatInt(s.now().Add(-time.Minute).Unix(), 10) + "&sig=" + s.signer.Sign("/f/test/abc", s.now().Add(-time.Minute).Unix()),
	}
	for _, u := range bad {
		if rec := do(h, "GET", u); rec.Code != http.StatusForbidden {
			t.Errorf("%s: code %d, want 403", u, rec.Code)
		}
	}
}

func TestSignerKeysDiffer(t *testing.T) {
	a, b := NewSigner(), NewSigner()
	if a.Sign("/x", 1) == b.Sign("/x", 1) {
		t.Error("two signers share a key")
	}
}

func TestBadHostRejected(t *testing.T) {
	s := newTestServer(t, Config{}, nil)
	s.handle("GET /test-page", kindPage, okHandler)
	h := s.Handler()
	for _, host := range []string{`evil" onload=x`, "a b", "x/y", "<script>"} {
		rec := do(h, "GET", "/test-page", func(r *http.Request) { r.Host = host })
		if rec.Code != http.StatusBadRequest {
			t.Errorf("host %q: code %d", host, rec.Code)
		}
	}
	for _, host := range []string{"192.0.2.10:8090", "localhost", "[::1]:8080", "mail.lan"} {
		if rec := do(h, "GET", "/test-page", func(r *http.Request) { r.Host = host }); rec.Code != 200 {
			t.Errorf("host %q: code %d", host, rec.Code)
		}
	}
}

func TestAppOrigin(t *testing.T) {
	s := newTestServer(t, Config{}, nil)
	req := httptest.NewRequest("GET", "/", nil)
	req.Host = "192.0.2.10:8090"
	if got := s.appOrigin(req); got != "http://192.0.2.10:8090" {
		t.Errorf("origin = %q", got)
	}
	s2 := newTestServer(t, Config{Origin: "https://mail.example.org/"}, nil)
	if got := s2.appOrigin(req); got != "https://mail.example.org" {
		t.Errorf("configured origin = %q", got)
	}
}

func TestLoadConfig(t *testing.T) {
	t.Setenv("MAILVIEW_USER", "")
	t.Setenv("MAILVIEW_PASSWORD", "")
	t.Setenv("MAILVIEW_ADDR", "")
	cfg := LoadConfig()
	if cfg.Addr != ":8080" || cfg.MailRoot != "/mail" || cfg.NotmuchBin != "notmuch" {
		t.Errorf("defaults = %+v", cfg)
	}
}

// A DNS-rebinding page (evil.example resolving to the LAN IP) sends its own
// name as Host: only the configured origin's host is accepted.
func TestHostPinnedToOrigin(t *testing.T) {
	s := newTestServer(t, Config{Origin: "http://192.0.2.10:8090"}, nil)
	s.handle("GET /test-page", kindPage, okHandler)
	h := s.Handler()
	for host, want := range map[string]int{
		"192.0.2.10:8090": 200, "evil.example:8090": 400, "192.0.2.10:9999": 400, "localhost:8090": 400, "mail.lan:8090": 400,
	} {
		if rec := do(h, "GET", "/test-page", func(r *http.Request) { r.Host = host }); rec.Code != want {
			t.Errorf("host %q: code %d, want %d", host, rec.Code, want)
		}
	}
}

// Behind a TLS-terminating proxy the app sees plain HTTP with
// "Host: mail.example.org" (no port) for an https:// origin.
func TestHostPinnedToHTTPSOriginBehindProxy(t *testing.T) {
	s := newTestServer(t, Config{Origin: "https://mail.example.org"}, nil)
	s.handle("GET /test-page", kindPage, okHandler)
	h := s.Handler()
	for host, want := range map[string]int{
		"mail.example.org": 200, "mail.example.org:443": 200, "MAIL.example.org": 200,
		"mail.example.org:8443": 400, "mail.example.org:80": 400, "evil.example": 400,
	} {
		if rec := do(h, "GET", "/test-page", func(r *http.Request) { r.Host = host }); rec.Code != want {
			t.Errorf("host %q: code %d, want %d", host, rec.Code, want)
		}
	}
}

// Without MAILVIEW_ORIGIN, names need MAILVIEW_HOSTS; IP literals and
// localhost are always fine.
func TestHostNamesNeedAllowlist(t *testing.T) {
	s := newTestServer(t, Config{Hosts: []string{}}, nil)
	s.handle("GET /test-page", kindPage, okHandler)
	h := s.Handler()
	for host, want := range map[string]int{
		"192.0.2.10:8090": 200, "127.0.0.1": 200, "localhost:8080": 200, "[::1]:8080": 200,
		"evil.example:8090": 400, "mail.lan": 400, "1.2.3.4.evil.example": 400,
	} {
		if rec := do(h, "GET", "/test-page", func(r *http.Request) { r.Host = host }); rec.Code != want {
			t.Errorf("host %q: code %d, want %d", host, rec.Code, want)
		}
	}
	s = newTestServer(t, Config{Hosts: []string{"Mail.Lan"}}, nil)
	s.handle("GET /test-page", kindPage, okHandler)
	if rec := do(s.Handler(), "GET", "/test-page", func(r *http.Request) { r.Host = "mail.lan:8090" }); rec.Code != 200 {
		t.Errorf("allowlisted host: code %d", rec.Code)
	}
}

func TestLoadConfigHosts(t *testing.T) {
	t.Setenv("MAILVIEW_HOSTS", " mail.lan, nas.local ,")
	if got := LoadConfig().Hosts; len(got) != 2 || got[0] != "mail.lan" || got[1] != "nas.local" {
		t.Errorf("hosts = %q", got)
	}
}

// A relative notmuch path (e.g. from .env) is made absolute, since notmuch
// runs with "/" as its working directory.
func TestLoadConfigRelativeNotmuch(t *testing.T) {
	t.Setenv("MAILVIEW_NOTMUCH", "scripts/notmuch-ssh.sh")
	if got := LoadConfig().NotmuchBin; !filepath.IsAbs(got) || !strings.HasSuffix(got, "/scripts/notmuch-ssh.sh") {
		t.Errorf("bin = %q", got)
	}
	t.Setenv("MAILVIEW_NOTMUCH", "notmuch")
	if got := LoadConfig().NotmuchBin; got != "notmuch" {
		t.Errorf("bare name changed: %q", got)
	}
}
