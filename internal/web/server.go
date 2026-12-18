// Package web serves the notmuch-more UI.
package web

import (
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"html/template"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/ricardoalcantara/notmuch-more/internal/nm"
)

// Config comes from the environment (see LoadConfig).
type Config struct {
	Addr       string   // listen address, default :8080
	MailRoot   string   // Maildir root (read-only), default /mail
	NotmuchBin string   // default "notmuch"
	Origin     string   // optional fixed app origin, e.g. http://192.168.1.10:8090; Host must match it
	Hosts      []string // without Origin: host names accepted besides IP literals and localhost
	// AccountTags are tags that mark which account a mail came from (e.g.
	// "work,personal"): listed under Accounts and shown as coloured pills.
	AccountTags []string
	User        string // optional basic auth
	Password    string
	// SyncDir enables the Sync button: the app writes a request file there
	// and reads the host's status file (see sync.go). Empty: no button.
	SyncDir string
}

// LoadConfig reads MAILVIEW_* environment variables.
func LoadConfig() Config {
	get := func(k, def string) string {
		if v := os.Getenv(k); v != "" {
			return v
		}
		return def
	}
	return Config{
		Addr:        get("MAILVIEW_ADDR", ":8080"),
		MailRoot:    get("MAILVIEW_MAILROOT", "/mail"),
		NotmuchBin:  absIfPath(get("MAILVIEW_NOTMUCH", "notmuch")),
		Origin:      strings.TrimRight(os.Getenv("MAILVIEW_ORIGIN"), "/"),
		Hosts:       splitList(os.Getenv("MAILVIEW_HOSTS")),
		AccountTags: splitList(os.Getenv("MAILVIEW_ACCOUNT_TAGS")),
		User:        os.Getenv("MAILVIEW_USER"),
		Password:    os.Getenv("MAILVIEW_PASSWORD"),
		SyncDir:     absDir(os.Getenv("MAILVIEW_SYNC_DIR")),
	}
}

func absDir(p string) string {
	if p == "" {
		return ""
	}
	if abs, err := filepath.Abs(p); err == nil {
		return abs
	}
	return p
}

// absIfPath makes a relative path absolute (notmuch runs with "/" as its
// working directory); a bare command name is left for PATH lookup.
func absIfPath(p string) string {
	if strings.ContainsRune(p, '/') && !filepath.IsAbs(p) {
		if abs, err := filepath.Abs(p); err == nil {
			return abs
		}
	}
	return p
}

func splitList(v string) []string {
	var out []string
	for _, f := range strings.Split(v, ",") {
		if f = strings.TrimSpace(f); f != "" {
			out = append(out, f)
		}
	}
	return out
}

// Server holds the app state.
type Server struct {
	cfg    Config
	nm     *nm.Client
	signer *Signer
	mux    *http.ServeMux
	now    func() time.Time
	tmpl   *template.Template
	static *staticFiles
	side   sidebarCache
	sync   syncState
	// sha256 of credentials, compared in constant time
	userHash, passHash [32]byte
}

// kind selects the security headers and access rule of a route.
type kind int

const (
	kindPage           kind = iota // app pages: strict CSP, auth
	kindDownload                   // attachments/raw: sandbox CSP, auth
	kindFrame                      // iframe HTML: handler sets CSP, signature instead of auth
	kindSignedDownload             // cid images loaded from the iframe: signature instead of auth
	kindStatic                     // embedded CSS/JS: no auth
)

const pageCSP = "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' data:; " +
	"frame-src 'self'; connect-src 'self'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'"

const downloadCSP = "default-src 'none'; sandbox"

// NewServer validates the config and registers the routes.
func NewServer(cfg Config, nmc *nm.Client) (*Server, error) {
	if (cfg.User == "") != (cfg.Password == "") {
		return nil, errors.New("set both MAILVIEW_USER and MAILVIEW_PASSWORD, or neither")
	}
	if cfg.Origin != "" && !originRe.MatchString(cfg.Origin) {
		return nil, errors.New("MAILVIEW_ORIGIN must look like http(s)://host[:port]")
	}
	s := &Server{
		cfg:      cfg,
		nm:       nmc,
		signer:   NewSigner(),
		mux:      http.NewServeMux(),
		now:      time.Now,
		userHash: sha256.Sum256([]byte(cfg.User)),
		passHash: sha256.Sum256([]byte(cfg.Password)),
	}
	s.cfg.Origin = strings.TrimRight(cfg.Origin, "/")
	s.handle("GET /healthz", kindStatic, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok\n")) })
	if err := s.routes(); err != nil {
		return nil, err
	}
	return s, nil
}

// Handler returns the root handler.
func (s *Server) Handler() http.Handler {
	return s.checkHost(s.logRequests(s.mux))
}

// handle registers h with the headers and access rule of k.
func (s *Server) handle(pattern string, k kind, h http.HandlerFunc) {
	var hh http.Handler = h
	switch k {
	case kindFrame, kindSignedDownload:
		hh = s.requireSig(hh)
	case kindPage, kindDownload:
		hh = s.basicAuth(hh)
	}
	s.mux.Handle(pattern, headers(k, hh))
}

func headers(k kind, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		switch k {
		case kindPage:
			h.Set("Content-Security-Policy", pageCSP)
			h.Set("X-Frame-Options", "DENY")
			h.Set("Cross-Origin-Opener-Policy", "same-origin")
			h.Set("Cache-Control", "private, no-cache")
		case kindDownload, kindSignedDownload:
			h.Set("Content-Security-Policy", downloadCSP)
			h.Set("X-Frame-Options", "DENY")
		case kindFrame:
			// The handler replaces this with the per-message policy.
			h.Set("Content-Security-Policy", downloadCSP)
			h.Set("X-DNS-Prefetch-Control", "off")
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) basicAuth(next http.Handler) http.Handler {
	if s.cfg.User == "" {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, p, ok := r.BasicAuth()
		uh, ph := sha256.Sum256([]byte(u)), sha256.Sum256([]byte(p))
		if !ok || subtle.ConstantTimeCompare(uh[:], s.userHash[:])&subtle.ConstantTimeCompare(ph[:], s.passHash[:]) != 1 {
			w.Header().Set("WWW-Authenticate", `Basic realm="notmuch-more", charset="UTF-8"`)
			http.Error(w, "authentication required", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) requireSig(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		exp, err := strconv.ParseInt(q.Get("exp"), 10, 64)
		if err != nil || !s.signer.Verify(r.URL.Path, q.Get("sig"), exp, s.now()) {
			http.Error(w, "link expired or invalid: reload the page", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

var (
	hostRe   = regexp.MustCompile(`^(?:[A-Za-z0-9.\-]+|\[[0-9A-Fa-f:.]+\])(?::\d{1,5})?$`)
	originRe = regexp.MustCompile(`^https?://(?:[A-Za-z0-9.\-]+|\[[0-9A-Fa-f:.]+\])(?::\d{1,5})?/?$`)
)

// checkHost rejects requests whose Host header could not be a plain host,
// since the app origin (used in CSP and cid URLs) is derived from it, and
// requests for a host this app is not served as. The second check stops DNS
// rebinding: a page at evil.example that re-resolves to the LAN IP is
// same-origin with itself and could otherwise read all mail when auth is off.
func (s *Server) checkHost(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !hostRe.MatchString(r.Host) || !s.hostAllowed(r.Host) {
			http.Error(w, "bad host", http.StatusBadRequest)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// hostAllowed: with an Origin, Host must be its host and port; otherwise an
// IP literal, localhost, or a name listed in Hosts.
func (s *Server) hostAllowed(host string) bool {
	req := &url.URL{Host: host}
	name := strings.ToLower(req.Hostname())
	if s.cfg.Origin != "" {
		o, err := url.Parse(s.cfg.Origin)
		if err != nil {
			return false
		}
		// A Host without a port means the default port of the scheme the
		// browser used, which a TLS-terminating proxy hides from us.
		return name == strings.ToLower(o.Hostname()) && (req.Port() == "" || req.Port() == portOf(o.Port(), o.Scheme))
	}
	if name == "localhost" || net.ParseIP(name) != nil {
		return true
	}
	for _, h := range s.cfg.Hosts {
		if strings.EqualFold(h, name) {
			return true
		}
	}
	return false
}

func portOf(port, scheme string) string {
	switch {
	case port != "":
		return port
	case scheme == "https":
		return "443"
	}
	return "80"
}

// appOrigin is the origin the browser uses to reach this app.
func (s *Server) appOrigin(r *http.Request) string {
	if s.cfg.Origin != "" {
		return s.cfg.Origin
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(code int) {
	s.status = code
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusRecorder) Unwrap() http.ResponseWriter { return s.ResponseWriter }

// logRequests logs the matched route pattern, status and duration only:
// no queries, message ids or content.
func (s *Server) logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		pattern := r.Pattern
		if pattern == "" {
			pattern = r.Method + " (unmatched)"
		}
		log.Printf("%s %d %s", pattern, rec.status, time.Since(start).Round(time.Millisecond))
	})
}
