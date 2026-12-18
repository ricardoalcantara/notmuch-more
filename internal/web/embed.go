package web

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"html/template"
	"io/fs"
	"log"
	"net/http"
)

//go:embed templates/*.html
var templateFS embed.FS

// static holds app.js, favicon.svg and the generated app.css (if built).
//
//go:embed static
var staticFS embed.FS

type staticFiles struct {
	fs      fs.FS
	version map[string]string
}

func loadStatic() (*staticFiles, error) {
	sub, err := fs.Sub(staticFS, "static")
	if err != nil {
		return nil, err
	}
	st := &staticFiles{fs: sub, version: map[string]string{}}
	err = fs.WalkDir(sub, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := fs.ReadFile(sub, p)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(b)
		st.version[p] = hex.EncodeToString(sum[:6])
		return nil
	})
	if _, ok := st.version["app.css"]; !ok {
		log.Printf("warning: static/app.css not embedded; run 'make css' before building")
	}
	return st, err
}

// url returns /static/<name>?v=<content hash> for cache busting.
func (st *staticFiles) url(name string) string {
	return "/static/" + name + "?v=" + st.version[name]
}

func (st *staticFiles) handler() http.Handler {
	fsrv := http.StripPrefix("/static/", http.FileServerFS(st.fs))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		fsrv.ServeHTTP(w, r)
	})
}

func parseTemplates() (*template.Template, error) {
	return template.New("").Funcs(template.FuncMap{"num": thousands}).ParseFS(templateFS, "templates/*.html")
}

// render executes a template into a buffer first, so a template error
// becomes a clean 500 instead of a half-written page.
func (s *Server) render(w http.ResponseWriter, status int, name string, data any) {
	var buf bytes.Buffer
	if err := s.tmpl.ExecuteTemplate(&buf, name, data); err != nil {
		log.Printf("template %s: %v", name, err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(buf.Bytes())
}

// thousands formats n as 12,345.
func thousands(n int) string {
	s := itoa64(int64(n))
	start := 0
	if n < 0 {
		start = 1
	}
	for i := len(s) - 3; i > start; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}
