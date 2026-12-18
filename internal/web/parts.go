package web

import (
	"context"
	"errors"
	"log"
	"net/http"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/ricardoalcantara/notmuch-more/internal/mail"
	"github.com/ricardoalcantara/notmuch-more/internal/nm"
)

// frameCSP is the policy for an email's HTML document: no scripts, no
// requests except images from this app (cid:) and data: URLs, unless the
// reader asked for remote images for this one message.
func frameCSP(origin string, remoteImages bool) string {
	img := "img-src " + origin + " data:"
	if remoteImages {
		img += " https:"
	}
	return "default-src 'none'; style-src 'unsafe-inline'; " + img + "; font-src data:; " +
		"form-action 'none'; frame-ancestors " + origin + "; sandbox allow-popups allow-popups-to-escape-sandbox"
}

// findPart returns part id anywhere in the tree, including forwarded messages.
func findPart(parts []nm.Part, id int) (nm.Part, bool) {
	for _, p := range parts {
		if p.ID == id {
			return p, true
		}
		if q, ok := findPart(p.Children(), id); ok {
			return q, true
		}
		for _, m := range p.Embedded() {
			if q, ok := findPart(m.Body, id); ok {
				return q, true
			}
		}
	}
	return nm.Part{}, false
}

// collectCIDs maps every Content-ID in the tree to its part id.
func collectCIDs(parts []nm.Part, out map[string]int) {
	for _, p := range parts {
		if cid := strings.Trim(strings.TrimSpace(p.ContentID), "<>"); cid != "" {
			if _, dup := out[cid]; !dup {
				out[cid] = p.ID
			}
		}
		collectCIDs(p.Children(), out)
		for _, m := range p.Embedded() {
			collectCIDs(m.Body, out)
		}
	}
}

// msgPart parses {msg} and {part} path values.
func msgPart(r *http.Request) (msgID string, part int, ok bool) {
	msgID, ok = nm.DecodeMsgID(r.PathValue("msg"))
	if !ok {
		return "", 0, false
	}
	if p := r.PathValue("part"); p != "" {
		part, ok = nm.ParsePart(p)
	}
	return msgID, part, ok
}

// plainError answers a resource request (iframe, download) with short text.
func plainError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, nm.ErrNotFound):
		http.Error(w, "not found", http.StatusNotFound)
	case errors.Is(err, nm.ErrBusy):
		w.Header().Set("Retry-After", "5")
		http.Error(w, busyMessage, http.StatusServiceUnavailable)
	case errors.Is(err, context.Canceled):
	default:
		log.Printf("notmuch error: %v", err)
		http.Error(w, "error reading the index", http.StatusInternalServerError)
	}
}

func (s *Server) handleFrame(w http.ResponseWriter, r *http.Request) {
	msgID, part, ok := msgPart(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	m, err := s.nm.ShowMessage(r.Context(), msgID, true)
	if err != nil {
		plainError(w, err)
		return
	}
	p, ok := findPart(m.Body, part)
	src, isText := p.Text()
	if !ok || !isText || !strings.EqualFold(strings.TrimSpace(p.ContentType), "text/html") {
		http.NotFound(w, r)
		return
	}
	origin := s.appOrigin(r)
	cids := map[string]int{}
	collectCIDs(m.Body, cids)
	enc, now := nm.EncodeMsgID(msgID), s.now()
	out := mail.PrepareHTML(src, func(cid string) (string, bool) {
		id, ok := cids[cid]
		if !ok {
			return "", false
		}
		return origin + s.signer.URL("/f/part/"+enc+"/"+strconv.Itoa(id), now), true
	})
	h := w.Header()
	h.Set("Content-Security-Policy", frameCSP(origin, r.URL.Query().Get("images") == "1"))
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "private, max-age=3600")
	_, _ = w.Write([]byte(out))
}

// inlineImageTypes are the only image types ever served with their real
// Content-Type, and only when the bytes agree. Everything else (SVG and
// HTML included) is application/octet-stream.
var inlineImageTypes = map[string]bool{"image/png": true, "image/jpeg": true, "image/gif": true, "image/webp": true}

var charsetRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,39}$`)

// typeAliases maps old or non-standard names to the real type.
var typeAliases = map[string]string{"image/pjpeg": "image/jpeg", "image/jpg": "image/jpeg", "image/x-png": "image/png"}

// byExtension is used only for generic binary parts, and only for types
// that are served when the bytes match: never text, HTML or SVG.
var byExtension = map[string]string{".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".png": "image/png",
	".gif": "image/gif", ".webp": "image/webp", ".pdf": "application/pdf"}

// partType is a part's declared type, cleaned up: lower case, aliases
// resolved, and generic binary types narrowed by the file extension.
func partType(declared, filename string) string {
	ct := strings.ToLower(strings.TrimSpace(declared))
	if t, ok := typeAliases[ct]; ok {
		return t
	}
	switch ct {
	case "", "application/octet-stream", "binary/octet-stream", "application/x-download", "application/force-download":
		if t, ok := byExtension[strings.ToLower(filepath.Ext(filename))]; ok {
			return t
		}
	}
	return ct
}

// viewable reports whether an attachment of the declared type may open in
// the browser. The bytes are checked again when it is served (viewType).
func viewable(declared string) bool {
	ct := strings.ToLower(strings.TrimSpace(declared))
	return inlineImageTypes[ct] || ct == "application/pdf" ||
		strings.HasPrefix(ct, "text/") && ct != "text/html" ||
		strings.HasPrefix(ct, "audio/") || strings.HasPrefix(ct, "video/")
}

// viewType is the Content-Type to show a part in the browser with, or ""
// when it must be downloaded instead. Nothing here can run script: no HTML,
// SVG or XML type is ever returned, text is always text/plain, and binary
// types are served only when the bytes match.
func viewType(declared, charset string, head []byte) string {
	ct := strings.ToLower(strings.TrimSpace(declared))
	if !viewable(ct) {
		return ""
	}
	sniffed, _, _ := strings.Cut(http.DetectContentType(head), ";")
	switch {
	case strings.HasPrefix(ct, "text/"):
		if charsetRe.MatchString(charset) {
			return "text/plain; charset=" + charset
		}
		return "text/plain"
	case inlineImageTypes[ct], ct == "application/pdf":
		if sniffed == ct {
			return ct
		}
	case strings.HasPrefix(sniffed, "audio/"), strings.HasPrefix(sniffed, "video/"), sniffed == "application/ogg":
		return sniffed
	}
	return ""
}

func (s *Server) handlePart(w http.ResponseWriter, r *http.Request) { s.servePart(w, r, false) }

// handleView shows an attachment in the browser when that is safe, and
// falls back to a download otherwise.
func (s *Server) handleView(w http.ResponseWriter, r *http.Request) { s.servePart(w, r, true) }

func (s *Server) servePart(w http.ResponseWriter, r *http.Request, view bool) {
	msgID, part, ok := msgPart(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	m, err := s.nm.ShowMessage(r.Context(), msgID, false)
	if err != nil {
		plainError(w, err)
		return
	}
	p, ok := findPart(m.Body, part)
	ct := strings.ToLower(strings.TrimSpace(p.ContentType))
	if !ok || strings.HasPrefix(ct, "multipart/") {
		http.NotFound(w, r)
		return
	}
	name := p.Filename
	if name == "" && ct == "message/rfc822" {
		name = "message-" + strconv.Itoa(part) + ".eml"
	}
	name = mail.SanitizeFilename(name, "part-"+strconv.Itoa(part)+".bin")
	pt := partType(ct, p.Filename)
	sw := &sniffWriter{w: w, decide: func(head []byte) (string, string) {
		if view {
			if t := viewType(pt, p.Charset, head); t != "" {
				return t, mail.InlineDisposition(name)
			}
		} else if inlineImageTypes[pt] && http.DetectContentType(head) == pt {
			return pt, mail.ContentDisposition(name)
		}
		return "application/octet-stream", mail.ContentDisposition(name)
	}}
	s.stream(w, sw, s.nm.StreamPart(r.Context(), msgID, part, sw))
}

func (s *Server) handleRaw(w http.ResponseWriter, r *http.Request) {
	msgID, _, ok := msgPart(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	m, err := s.nm.ShowMessage(r.Context(), msgID, false)
	if err != nil {
		plainError(w, err)
		return
	}
	name := mail.SanitizeFilename(m.Headers["Subject"], "message") + ".eml"
	sw := &sniffWriter{w: w, decide: func([]byte) (string, string) { return "message/rfc822", mail.ContentDisposition(name) }}
	s.stream(w, sw, s.nm.StreamRaw(r.Context(), msgID, sw))
}

// stream finishes a download: flushes a small body, or reports an error if
// nothing was sent yet. After headers are out, a failure aborts the
// connection so the browser sees a broken download, not a truncated file.
func (s *Server) stream(w http.ResponseWriter, sw *sniffWriter, err error) {
	if err == nil {
		sw.start()
		return
	}
	if !sw.started {
		plainError(w, err)
		return
	}
	log.Printf("download aborted: %v", err)
	panic(http.ErrAbortHandler)
}

// sniffWriter holds the first 512 bytes so the Content-Type and
// Content-Disposition can be checked against the content before any header
// is sent.
type sniffWriter struct {
	w       http.ResponseWriter
	decide  func(head []byte) (contentType, disposition string)
	buf     []byte
	started bool
}

func (s *sniffWriter) Write(p []byte) (int, error) {
	if s.started {
		return s.w.Write(p)
	}
	s.buf = append(s.buf, p...)
	if len(s.buf) >= 512 {
		if err := s.start(); err != nil {
			return 0, err
		}
	}
	return len(p), nil
}

func (s *sniffWriter) start() error {
	if s.started {
		return nil
	}
	s.started = true
	h := s.w.Header()
	ct, disp := s.decide(s.buf)
	h.Set("Content-Type", ct)
	h.Set("Content-Disposition", disp)
	h.Set("Cache-Control", "private, max-age=3600")
	s.w.WriteHeader(http.StatusOK)
	_, err := s.w.Write(s.buf)
	s.buf = nil
	return err
}
