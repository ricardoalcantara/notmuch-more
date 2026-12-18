package web

import (
	"bytes"
	"image"
	"image/png"
	"net/http"
	"strings"
	"testing"

	"github.com/ricardoalcantara/notmuch-more/internal/nm"
)

func pngData(t *testing.T) []byte {
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

const svgMessage = `[[[{"id": "svg@x", "match": true, "filename": ["/mail/x"], "timestamp": 1, "tags": [], "headers": {"Subject": "svg"},
 "body": [{"id": 1, "content-type": "multipart/mixed", "content": [
   {"id": 2, "content-type": "text/plain", "content": "hi"},
   {"id": 3, "content-type": "image/svg+xml", "content-disposition": "inline", "filename": "x.svg", "content-length": 50},
   {"id": 4, "content-type": "image/png", "content-disposition": "attachment", "filename": "fake.png", "content-length": 50}]}]}, []]]]`

func partsServer(t *testing.T, cfg Config, stream []byte) (*Server, *fakeNM) {
	f := &fakeNM{threads: 1, stream: stream, show: map[string][]byte{
		`id:"newsletter-1@example.com"`: readGolden(t, "newsletter-html.json"),
		`id:"cid-1@example.com"`:        readGolden(t, "cid-html.json"),
		`id:"attach-1@example.com"`:     readGolden(t, "attach.json"),
		`id:"svg@x"`:                    []byte(svgMessage),
	}}
	return newTestServer(t, cfg, f), f
}

func enc(id string) string { return nm.EncodeMsgID(id) }

func TestFrameCSPDefaultBlocksRemote(t *testing.T) {
	s, _ := partsServer(t, Config{}, nil)
	rec := do(s.Handler(), "GET", s.signer.URL("/f/html/"+enc("newsletter-1@example.com")+"/3", s.now()))
	if rec.Code != 200 {
		t.Fatalf("code %d: %s", rec.Code, rec.Body)
	}
	want := "default-src 'none'; style-src 'unsafe-inline'; img-src http://mail.lan:8090 data:; font-src data:; " +
		"form-action 'none'; frame-ancestors http://mail.lan:8090; sandbox allow-popups allow-popups-to-escape-sandbox"
	if got := rec.Header().Get("Content-Security-Policy"); got != want {
		t.Errorf("CSP\n got %s\nwant %s", got, want)
	}
	if rec.Header().Get("Content-Type") != "text/html; charset=utf-8" || rec.Header().Get("Referrer-Policy") != "no-referrer" {
		t.Errorf("headers = %v", rec.Header())
	}
	body := rec.Body.String()
	if !strings.Contains(body, `<base target="_blank"/>`) || !strings.Contains(body, "Weekly digest") {
		t.Errorf("body = %.300s", body)
	}
}

func TestFrameImagesParamAddsHTTPS(t *testing.T) {
	s, _ := partsServer(t, Config{}, nil)
	rec := do(s.Handler(), "GET", s.signer.URL("/f/html/"+enc("newsletter-1@example.com")+"/3", s.now())+"&images=1")
	if csp := rec.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "img-src http://mail.lan:8090 data: https:;") {
		t.Errorf("CSP = %s", csp)
	}
}

func TestFrameRequiresSig(t *testing.T) {
	s, _ := partsServer(t, Config{}, nil)
	if rec := do(s.Handler(), "GET", "/f/html/"+enc("newsletter-1@example.com")+"/3"); rec.Code != http.StatusForbidden {
		t.Errorf("code %d", rec.Code)
	}
}

func TestFrameRejectsNonHTMLPart(t *testing.T) {
	s, _ := partsServer(t, Config{}, nil)
	for _, part := range []string{"2", "1", "9"} {
		rec := do(s.Handler(), "GET", s.signer.URL("/f/html/"+enc("newsletter-1@example.com")+"/"+part, s.now()))
		if rec.Code != 404 {
			t.Errorf("part %s: code %d", part, rec.Code)
		}
	}
}

func TestFrameRewritesCID(t *testing.T) {
	s, _ := partsServer(t, Config{}, nil)
	body := do(s.Handler(), "GET", s.signer.URL("/f/html/"+enc("cid-1@example.com")+"/2", s.now())).Body.String()
	want := `src="http://mail.lan:8090/f/part/` + enc("cid-1@example.com") + `/3?exp=`
	if !strings.Contains(body, want) || strings.Contains(body, "cid:logo") {
		t.Errorf("cid not rewritten: %s", body)
	}
}

func TestAttachmentAlwaysAttachment(t *testing.T) {
	s, _ := partsServer(t, Config{}, []byte("<html><script>alert('evil')</script></html>"))
	rec := do(s.Handler(), "GET", "/part/"+enc("attach-1@example.com")+"/4")
	h := rec.Header()
	if rec.Code != 200 || h.Get("Content-Type") != "application/octet-stream" {
		t.Fatalf("code %d type %q", rec.Code, h.Get("Content-Type"))
	}
	if h.Get("Content-Disposition") != `attachment; filename="evil.html"; filename*=UTF-8''evil.html` {
		t.Errorf("disposition = %q", h.Get("Content-Disposition"))
	}
	if h.Get("Content-Security-Policy") != "default-src 'none'; sandbox" || h.Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("headers = %v", h)
	}
	if !strings.Contains(rec.Body.String(), "alert('evil')") {
		t.Error("body not streamed")
	}
}

func TestAttachmentUnicodeName(t *testing.T) {
	s, _ := partsServer(t, Config{}, []byte("%PDF-1.4"))
	rec := do(s.Handler(), "GET", "/part/"+enc("attach-1@example.com")+"/3")
	if got := rec.Header().Get("Content-Disposition"); got != `attachment; filename="relat_rio.pdf"; filename*=UTF-8''relat%C3%B3rio.pdf` {
		t.Errorf("disposition = %q", got)
	}
}

func TestPNGServedAsImage(t *testing.T) {
	s, _ := partsServer(t, Config{}, pngData(t))
	rec := do(s.Handler(), "GET", s.signer.URL("/f/part/"+enc("cid-1@example.com")+"/3", s.now()))
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "image/png" || !strings.HasPrefix(rec.Header().Get("Content-Disposition"), "attachment;") {
		t.Errorf("code %d headers %v", rec.Code, rec.Header())
	}
}

func TestSVGNotImage(t *testing.T) {
	s, _ := partsServer(t, Config{}, []byte(`<svg xmlns="http://www.w3.org/2000/svg" onload="alert(1)"/>`))
	rec := do(s.Handler(), "GET", "/part/"+enc("svg@x")+"/3")
	if rec.Header().Get("Content-Type") != "application/octet-stream" {
		t.Errorf("svg served as %q", rec.Header().Get("Content-Type"))
	}
}

func TestDeclaredPNGWithHTMLContent(t *testing.T) {
	s, _ := partsServer(t, Config{}, []byte("<html><body>not a png</body></html>"))
	rec := do(s.Handler(), "GET", "/part/"+enc("svg@x")+"/4")
	if rec.Header().Get("Content-Type") != "application/octet-stream" {
		t.Errorf("mismatched png served as %q", rec.Header().Get("Content-Type"))
	}
}

func TestRawDownloadName(t *testing.T) {
	s, f := partsServer(t, Config{}, []byte("From: x\n\nbody"))
	rec := do(s.Handler(), "GET", "/raw/"+enc("attach-1@example.com"))
	h := rec.Header()
	if rec.Code != 200 || h.Get("Content-Type") != "message/rfc822" ||
		h.Get("Content-Disposition") != `attachment; filename="Documents attached.eml"; filename*=UTF-8''Documents%20attached.eml` {
		t.Errorf("code %d headers %v", rec.Code, h)
	}
	last := f.calls[len(f.calls)-1]
	if strings.Join(last, " ") != `show --format=raw -- id:"attach-1@example.com"` {
		t.Errorf("raw args = %q", last)
	}
}

func TestBadPart404(t *testing.T) {
	s, _ := partsServer(t, Config{}, []byte("x"))
	for _, u := range []string{
		"/part/" + enc("attach-1@example.com") + "/0",
		"/part/" + enc("attach-1@example.com") + "/abc",
		"/part/" + enc("attach-1@example.com") + "/1", // multipart container
		"/part/" + enc("attach-1@example.com") + "/99",
		"/part/!!!/1",
		"/part/" + enc("nope@x") + "/1",
		"/raw/" + enc("nope@x"),
		"/raw/%00",
	} {
		if rec := do(s.Handler(), "GET", u); rec.Code != 404 {
			t.Errorf("%s: code %d", u, rec.Code)
		}
	}
}

func TestPartAuth(t *testing.T) {
	s, _ := partsServer(t, Config{User: "u", Password: "p"}, pngData(t))
	if rec := do(s.Handler(), "GET", "/part/"+enc("cid-1@example.com")+"/3"); rec.Code != 401 {
		t.Errorf("unauthenticated /part: %d", rec.Code)
	}
	if rec := do(s.Handler(), "GET", "/raw/"+enc("cid-1@example.com")); rec.Code != 401 {
		t.Errorf("unauthenticated /raw: %d", rec.Code)
	}
	if rec := do(s.Handler(), "GET", s.signer.URL("/f/part/"+enc("cid-1@example.com")+"/3", s.now())); rec.Code != 200 {
		t.Errorf("signed /f/part without auth: %d", rec.Code)
	}
}

func TestStreamBusyBeforeOutput(t *testing.T) {
	s, f := partsServer(t, Config{}, nil)
	f.streamErr = nm.ErrBusy
	if rec := do(s.Handler(), "GET", "/part/"+enc("attach-1@example.com")+"/3"); rec.Code != 503 {
		t.Errorf("code %d", rec.Code)
	}
}
