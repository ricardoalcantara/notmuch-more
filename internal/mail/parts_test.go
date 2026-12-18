package mail

import (
	"encoding/json"
	"testing"

	"github.com/ricardoalcantara/notmuch-more/internal/nm"
)

func body(t *testing.T, js string) []nm.Part {
	t.Helper()
	var ps []nm.Part
	if err := json.Unmarshal([]byte(js), &ps); err != nil {
		t.Fatal(err)
	}
	return ps
}

func TestPickBodyAlternative(t *testing.T) {
	v := Analyze(body(t, `[{"id":1,"content-type":"multipart/alternative","content":[
		{"id":2,"content-type":"text/plain","content":"plain version"},
		{"id":3,"content-type":"text/html","content-length":100}]}]`))
	if v.HTMLPart != 3 || v.TextPart != 2 || v.Text != "plain version" {
		t.Errorf("view = %+v", v)
	}
	if len(v.Attachments) != 0 {
		t.Errorf("attachments = %+v", v.Attachments)
	}
}

func TestPickBodyHTMLInsideRelated(t *testing.T) {
	v := Analyze(body(t, `[{"id":1,"content-type":"multipart/alternative","content":[
		{"id":2,"content-type":"text/plain","content":"p"},
		{"id":3,"content-type":"multipart/related","content":[
			{"id":4,"content-type":"text/html"},
			{"id":5,"content-type":"image/png","content-id":"logo@x","filename":"logo.png","content-disposition":"inline","content-length":4000,"content-transfer-encoding":"base64"}]}]}]`))
	if v.HTMLPart != 4 || v.TextPart != 2 {
		t.Errorf("view = %+v", v)
	}
	if v.CIDs["logo@x"] != 5 {
		t.Errorf("cids = %v", v.CIDs)
	}
	if len(v.Attachments) != 0 {
		t.Errorf("inline cid image listed as attachment: %+v", v.Attachments)
	}
}

func TestPickBodyAttachmentOnly(t *testing.T) {
	v := Analyze(body(t, `[{"id":1,"content-type":"multipart/mixed","content":[
		{"id":2,"content-type":"application/octet-stream","content-disposition":"attachment","filename":"data.bin","content-length":1640,"content-transfer-encoding":"base64"}]}]`))
	if v.HTMLPart != 0 || v.TextPart != 0 || v.Text != "" {
		t.Errorf("view = %+v", v)
	}
	if len(v.Attachments) != 1 || v.Attachments[0].Name != "data.bin" || v.Attachments[0].Part != 2 {
		t.Errorf("attachments = %+v", v.Attachments)
	}
}

func TestTextAttachmentIsNotBody(t *testing.T) {
	v := Analyze(body(t, `[{"id":1,"content-type":"multipart/mixed","content":[
		{"id":2,"content-type":"text/plain","content":"real body"},
		{"id":3,"content-type":"text/html","content-disposition":"attachment","filename":"evil.html","content-length":80}]}]`))
	if v.HTMLPart != 0 || v.TextPart != 2 {
		t.Errorf("view = %+v", v)
	}
	if len(v.Attachments) != 1 || v.Attachments[0].Type != "text/html" {
		t.Errorf("attachments = %+v", v.Attachments)
	}
}

func TestPickBodyNestedRFC822(t *testing.T) {
	v := Analyze(body(t, `[{"id":1,"content-type":"multipart/mixed","content":[
		{"id":2,"content-type":"text/plain","content":"Forwarding this."},
		{"id":3,"content-type":"message/rfc822","content-disposition":"inline","content":[
			{"headers":{"Subject":"Original","From":"Carol <carol@example.com>"},
			 "body":[{"id":4,"content-type":"text/plain","content":"inner body"}]}]}]}]`))
	if v.TextPart != 2 || v.Text != "Forwarding this." {
		t.Errorf("outer body = %+v", v)
	}
	if len(v.Embedded) != 1 || v.Embedded[0].Headers["Subject"] != "Original" || v.Embedded[0].View.Text != "inner body" {
		t.Fatalf("embedded = %+v", v.Embedded)
	}
	if len(v.Attachments) != 1 || v.Attachments[0].Part != 3 || v.Attachments[0].Name != "Original.eml" {
		t.Errorf("rfc822 attachment = %+v", v.Attachments)
	}
}

func TestPickBodyOnlyRFC822(t *testing.T) {
	v := Analyze(body(t, `[{"id":1,"content-type":"message/rfc822","content":[
		{"headers":{"Subject":"Inner"},"body":[{"id":2,"content-type":"text/html"}]}]}]`))
	if v.HTMLPart != 0 || v.TextPart != 0 || len(v.Embedded) != 1 || v.Embedded[0].View.HTMLPart != 2 {
		t.Errorf("view = %+v", v)
	}
}

func TestCIDMap(t *testing.T) {
	v := Analyze(body(t, `[{"id":1,"content-type":"multipart/related","content":[
		{"id":2,"content-type":"text/html"},
		{"id":3,"content-type":"image/gif","content-id":"<a@b>"}]}]`))
	if v.CIDs["a@b"] != 3 {
		t.Errorf("cids = %v", v.CIDs)
	}
}

func TestBase64SizeEstimate(t *testing.T) {
	// Real attachment on the server: 69,063,366 encoded bytes, 51,124,830 decoded.
	got := DecodedSize(nm.Part{Length: 69063366, Encoding: "base64"})
	if got < 50_600_000 || got > 51_700_000 {
		t.Errorf("DecodedSize = %d, want ~51,124,830", got)
	}
	if got := DecodedSize(nm.Part{Length: 1000, Encoding: "7bit"}); got != 1000 {
		t.Errorf("7bit size = %d", got)
	}
}

func TestHumanSize(t *testing.T) {
	cases := map[int64]string{0: "0 B", 512: "512 B", 1536: "1.5 KB", 51124830: "48.8 MB"}
	for n, want := range cases {
		if got := HumanSize(n); got != want {
			t.Errorf("HumanSize(%d) = %q, want %q", n, got, want)
		}
	}
}

// Only images referenced from an HTML body are hidden from the list.
func TestInlineCIDHiddenOnlyForImagesWithHTML(t *testing.T) {
	v := Analyze(body(t, `[{"id":1,"content-type":"multipart/related","content":[
		{"id":2,"content-type":"text/html"},
		{"id":3,"content-type":"image/gif","content-id":"<a@b>"},
		{"id":4,"content-type":"application/pdf","content-disposition":"inline","content-id":"<c@d>","filename":"scan.pdf"}]}]`))
	if len(v.Attachments) != 1 || v.Attachments[0].Part != 4 {
		t.Errorf("with HTML: attachments = %+v", v.Attachments)
	}
	v = Analyze(body(t, `[{"id":1,"content-type":"multipart/mixed","content":[
		{"id":2,"content-type":"text/plain","content":"see photo"},
		{"id":3,"content-type":"image/jpeg","content-disposition":"inline","content-id":"<p@q>","filename":"photo.jpg"}]}]`))
	if len(v.Attachments) != 1 || v.Attachments[0].Part != 3 {
		t.Errorf("text only: attachments = %+v", v.Attachments)
	}
}
