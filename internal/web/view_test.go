package web

import (
	"regexp"
	"strings"
	"testing"

	"github.com/ricardoalcantara/notmuch-more/internal/nm"
)

// viewMessage has one attachment of each kind the viewer must handle.
const viewMessage = `[[[{"id": "view@x", "match": true, "filename": ["/mail/x"], "timestamp": 1, "tags": ["attachment"], "headers": {"Subject": "view"},
 "body": [{"id": 1, "content-type": "multipart/mixed", "content": [
   {"id": 2, "content-type": "text/plain", "content": "hi"},
   {"id": 3, "content-type": "application/pdf", "content-disposition": "attachment", "filename": "doc.pdf", "content-length": 50},
   {"id": 4, "content-type": "text/csv", "content-charset": "ISO-8859-1", "content-disposition": "attachment", "filename": "data.csv", "content-length": 50},
   {"id": 5, "content-type": "video/webm", "content-disposition": "attachment", "filename": "clip.webm", "content-length": 50},
   {"id": 6, "content-type": "application/zip", "content-disposition": "attachment", "filename": "a.zip", "content-length": 50},
   {"id": 7, "content-type": "text/html", "content-disposition": "attachment", "filename": "x.html", "content-length": 50},
   {"id": 8, "content-type": "image/svg+xml", "content-disposition": "attachment", "filename": "x.svg", "content-length": 50},
   {"id": 9, "content-type": "image/png", "content-disposition": "attachment", "filename": "p.png", "content-length": 50},
   {"id": 10, "content-type": "text/plain", "content-charset": "x\"; evil", "content-disposition": "attachment", "filename": "n.txt", "content-length": 50},
   {"id": 11, "content-type": "image/pjpeg", "content-disposition": "attachment", "filename": "old.jpg", "content-length": 50},
   {"id": 12, "content-type": "application/octet-stream", "content-disposition": "attachment", "filename": "photo.PNG", "content-length": 50},
   {"id": 13, "content-type": "application/octet-stream", "content-disposition": "attachment", "filename": "page.html", "content-length": 50}]}]}, []]]]`

func viewServer(t *testing.T, stream []byte) *Server {
	f := &fakeNM{threads: 1, stream: stream, show: map[string][]byte{
		`id:"view@x"`:             []byte(viewMessage),
		"thread:0000000000000001": []byte(viewMessage),
	}}
	return newTestServer(t, Config{}, f)
}

func viewPath(part string) string { return "/view/" + nm.EncodeMsgID("view@x") + "/" + part }

func TestViewPDFInline(t *testing.T) {
	s := viewServer(t, []byte("%PDF-1.4\n1 0 obj<<>>endobj\n"))
	rec := do(s.Handler(), "GET", viewPath("3"))
	h := rec.Header()
	if rec.Code != 200 || h.Get("Content-Type") != "application/pdf" {
		t.Fatalf("code %d type %q", rec.Code, h.Get("Content-Type"))
	}
	if h.Get("Content-Disposition") != `inline; filename="doc.pdf"; filename*=UTF-8''doc.pdf` {
		t.Errorf("disposition = %q", h.Get("Content-Disposition"))
	}
	if h.Get("Content-Security-Policy") != "default-src 'none'; sandbox" || h.Get("X-Content-Type-Options") != "nosniff" ||
		h.Get("X-Frame-Options") != "DENY" || h.Get("Referrer-Policy") != "no-referrer" {
		t.Errorf("headers = %v", h)
	}
}

func TestViewImageInline(t *testing.T) {
	s := viewServer(t, pngData(t))
	rec := do(s.Handler(), "GET", viewPath("9"))
	if rec.Header().Get("Content-Type") != "image/png" || !strings.HasPrefix(rec.Header().Get("Content-Disposition"), "inline;") {
		t.Errorf("headers = %v", rec.Header())
	}
}

// Any text/* except HTML is shown as plain text, whatever its bytes are.
func TestViewTextAsPlain(t *testing.T) {
	s := viewServer(t, []byte("<html><script>alert(1)</script>"))
	rec := do(s.Handler(), "GET", viewPath("4"))
	if rec.Header().Get("Content-Type") != "text/plain; charset=ISO-8859-1" || !strings.HasPrefix(rec.Header().Get("Content-Disposition"), "inline;") {
		t.Errorf("headers = %v", rec.Header())
	}
}

func TestViewTextBadCharsetDropped(t *testing.T) {
	s := viewServer(t, []byte("plain"))
	rec := do(s.Handler(), "GET", viewPath("10"))
	if got := rec.Header().Get("Content-Type"); got != "text/plain" {
		t.Errorf("type = %q", got)
	}
}

func TestViewMediaInline(t *testing.T) {
	s := viewServer(t, []byte("\x1A\x45\xDF\xA3\x9f\x42\x86\x81\x01\x42\xf7\x81\x01\x42\xf2\x81\x04\x42\xf3\x81\x08\x42\x82\x84webm"))
	rec := do(s.Handler(), "GET", viewPath("5"))
	if rec.Header().Get("Content-Type") != "video/webm" || !strings.HasPrefix(rec.Header().Get("Content-Disposition"), "inline;") {
		t.Errorf("headers = %v", rec.Header())
	}
}

// Types a browser could run script from, types it can't show, and bytes
// that don't match the declared type all fall back to a plain download.
func TestViewFallsBackToDownload(t *testing.T) {
	cases := map[string][]byte{
		"7": []byte("<html><script>alert(1)</script>"),                             // text/html
		"8": []byte(`<svg xmlns="http://www.w3.org/2000/svg" onload="alert(1)"/>`), // svg
		"6": []byte("PK\x03\x04zip"),                                               // zip
		"3": []byte("<html>not a pdf</html>"),                                      // declared pdf, html bytes
		"9": []byte("<html>not a png</html>"),                                      // declared png, html bytes
		"5": []byte("<html>not a video</html>"),                                    // declared webm, html bytes
	}
	for part, body := range cases {
		s := viewServer(t, body)
		rec := do(s.Handler(), "GET", viewPath(part))
		h := rec.Header()
		if rec.Code != 200 || h.Get("Content-Type") != "application/octet-stream" || !strings.HasPrefix(h.Get("Content-Disposition"), "attachment;") {
			t.Errorf("part %s: code %d type %q disp %q", part, rec.Code, h.Get("Content-Type"), h.Get("Content-Disposition"))
		}
		if h.Get("Content-Security-Policy") != "default-src 'none'; sandbox" {
			t.Errorf("part %s: CSP %q", part, h.Get("Content-Security-Policy"))
		}
	}
}

func TestViewRequiresAuth(t *testing.T) {
	f := &fakeNM{threads: 1, stream: []byte("%PDF-1.4"), show: map[string][]byte{`id:"view@x"`: []byte(viewMessage)}}
	s := newTestServer(t, Config{User: "u", Password: "p"}, f)
	if rec := do(s.Handler(), "GET", viewPath("3")); rec.Code != 401 {
		t.Errorf("code %d", rec.Code)
	}
}

func TestViewBadPart404(t *testing.T) {
	s := viewServer(t, nil)
	for _, p := range []string{"0", "abc", "1", "99"} {
		if rec := do(s.Handler(), "GET", viewPath(p)); rec.Code != 404 {
			t.Errorf("part %s: code %d", p, rec.Code)
		}
	}
}

// Viewable attachments open in a new tab; the rest download directly.
// Every attachment has its own download button.
func TestReaderAttachmentLinks(t *testing.T) {
	s := viewServer(t, nil)
	body := do(s.Handler(), "GET", "/?t=0000000000000001").Body.String()
	enc := nm.EncodeMsgID("view@x")
	for _, part := range []string{"3", "4", "5", "9", "10"} {
		re := regexp.MustCompile(`<a class="att-open" href="/view/` + enc + `/` + part + `" target="_blank" rel="noopener noreferrer"`)
		if !re.MatchString(body) {
			t.Errorf("part %s: no new-tab view link", part)
		}
	}
	for _, part := range []string{"6", "7", "8"} {
		if strings.Contains(body, "/view/"+enc+"/"+part+`"`) {
			t.Errorf("part %s: view link for a type that can't be shown", part)
		}
		if !regexp.MustCompile(`<a class="att-open" href="/part/` + enc + `/` + part + `" download`).MatchString(body) {
			t.Errorf("part %s: main link is not a download", part)
		}
	}
	for _, part := range []string{"3", "4", "5", "6", "7", "8", "9", "10"} {
		if !regexp.MustCompile(`<a class="att-dl[^"]*" href="/part/` + enc + `/` + part + `" download[^>]*aria-label="Download [^"]+"`).MatchString(body) {
			t.Errorf("part %s: no download button", part)
		}
	}
}

// A forwarded message's own attachments, and a forward inside a forward,
// are shown under it.
const forwardMessage = `[[[{"id": "fwd@x", "match": true, "filename": ["/mail/x"], "timestamp": 1, "tags": [], "headers": {"Subject": "Fwd: report", "From": "a@x"},
 "body": [{"id": 1, "content-type": "multipart/mixed", "content": [
   {"id": 2, "content-type": "text/plain", "content": "see below"},
   {"id": 3, "content-type": "message/rfc822", "content": [{"headers": {"Subject": "report", "From": "b@x"}, "body": [
     {"id": 4, "content-type": "multipart/mixed", "content": [
       {"id": 5, "content-type": "text/plain", "content": "report attached"},
       {"id": 6, "content-type": "application/pdf", "content-disposition": "attachment", "filename": "report.pdf", "content-length": 90},
       {"id": 7, "content-type": "message/rfc822", "content": [{"headers": {"Subject": "older thing", "From": "c@x"}, "body": [
         {"id": 8, "content-type": "text/plain", "content": "the oldest text"}]}]}]}]}]}]}]}, []]]]`

func TestReaderForwardedAttachments(t *testing.T) {
	f := &fakeNM{threads: 1, show: map[string][]byte{"thread:0000000000000001": []byte(forwardMessage)}}
	s := newTestServer(t, Config{}, f)
	body := do(s.Handler(), "GET", "/?t=0000000000000001").Body.String()
	enc := nm.EncodeMsgID("fwd@x")
	for _, want := range []string{`href="/view/` + enc + `/6"`, "report.pdf", "older thing", "the oldest text"} {
		if !strings.Contains(body, want) {
			t.Errorf("reader missing %q", want)
		}
	}
}

// Old mailers name JPEG "image/pjpeg"; phones send photos as
// application/octet-stream. Both open when the bytes really are the image.
func TestViewImageAliasesAndOctetStream(t *testing.T) {
	s := viewServer(t, pngData(t))
	if rec := do(s.Handler(), "GET", viewPath("12")); rec.Header().Get("Content-Type") != "image/png" ||
		!strings.HasPrefix(rec.Header().Get("Content-Disposition"), "inline;") {
		t.Errorf("octet-stream photo.PNG: %v", rec.Header())
	}
	// pjpeg declared, but PNG bytes: the bytes don't match, so download.
	if rec := do(s.Handler(), "GET", viewPath("11")); rec.Header().Get("Content-Type") != "application/octet-stream" {
		t.Errorf("mismatched pjpeg: %v", rec.Header())
	}
	jpeg := []byte("\xff\xd8\xff\xe0\x00\x10JFIF\x00\x01\x01\x00\x00\x01\x00\x01\x00\x00")
	s = viewServer(t, jpeg)
	if rec := do(s.Handler(), "GET", viewPath("11")); rec.Header().Get("Content-Type") != "image/jpeg" {
		t.Errorf("pjpeg: %v", rec.Header())
	}
	// An extension never makes HTML viewable.
	s = viewServer(t, []byte("<html><script>alert(1)</script>"))
	if rec := do(s.Handler(), "GET", viewPath("13")); rec.Header().Get("Content-Type") != "application/octet-stream" ||
		!strings.HasPrefix(rec.Header().Get("Content-Disposition"), "attachment;") {
		t.Errorf("octet-stream page.html: %v", rec.Header())
	}
	body := do(s.Handler(), "GET", "/?t=0000000000000001").Body.String()
	for part, want := range map[string]bool{"11": true, "12": true, "13": false} {
		if got := strings.Contains(body, `href="`+viewPath(part)+`"`); got != want {
			t.Errorf("reader view link for part %s = %v, want %v", part, got, want)
		}
	}
}
