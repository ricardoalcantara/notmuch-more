package nm

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"testing"
)

// cannedRunner returns fixed output and records the args it was called with.
type cannedRunner struct {
	out    []byte
	args   [][]string
	stream string
}

func (c *cannedRunner) Run(_ context.Context, args []string, _ io.Reader) ([]byte, error) {
	c.args = append(c.args, args)
	return c.out, nil
}

func (c *cannedRunner) Stream(_ context.Context, args []string, w io.Writer) error {
	c.args = append(c.args, args)
	_, err := io.WriteString(w, c.stream)
	return err
}

func golden(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestParseThreadNesting(t *testing.T) {
	r := &cannedRunner{out: golden(t, "thread.json")}
	msgs, err := NewClient(r).ShowThread(context.Background(), "0000000000000007")
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, m := range msgs {
		ids = append(ids, m.ID)
	}
	if strings.Join(ids, ",") != "thread-1@example.com,thread-2@example.org,thread-3@example.com" {
		t.Errorf("ids = %v", ids)
	}
	if msgs[1].Headers["Subject"] != "Re: Planning the trip" || msgs[0].Timestamp != 1797328800 {
		t.Errorf("msg = %+v", msgs[1])
	}
	args := strings.Join(r.args[0], " ")
	if args != "show --format=json --entire-thread=true --include-html=false -- thread:0000000000000007" {
		t.Errorf("args = %q", args)
	}
}

func TestShowThreadRejectsBadID(t *testing.T) {
	r := &cannedRunner{out: golden(t, "thread.json")}
	if _, err := NewClient(r).ShowThread(context.Background(), "thread:x or *"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v", err)
	}
	if len(r.args) != 0 {
		t.Error("notmuch called with an invalid thread id")
	}
}

func TestPartTextVsChildren(t *testing.T) {
	r := &cannedRunner{out: golden(t, "attach.json")}
	m, err := NewClient(r).ShowMessage(context.Background(), "attach-1@example.com", false)
	if err != nil {
		t.Fatal(err)
	}
	root := m.Body[0]
	if root.ContentType != "multipart/mixed" {
		t.Fatalf("root = %+v", root)
	}
	if _, ok := root.Text(); ok {
		t.Error("multipart reported as text")
	}
	kids := root.Children()
	if len(kids) != 3 {
		t.Fatalf("children = %d", len(kids))
	}
	if s, ok := kids[0].Text(); !ok || !strings.Contains(s, "Two attachments") {
		t.Errorf("text part = %q, %v", s, ok)
	}
	if kids[1].Filename != "relatório.pdf" || kids[1].Disposition != "attachment" || kids[1].Length == 0 {
		t.Errorf("pdf part = %+v", kids[1])
	}
	if kids[2].Filename != `../../evil".html` {
		t.Errorf("evil filename = %q", kids[2].Filename)
	}
}

func TestEmbeddedRFC822(t *testing.T) {
	r := &cannedRunner{out: golden(t, "forwarded.json")}
	m, err := NewClient(r).ShowMessage(context.Background(), "fwd-1@example.com", false)
	if err != nil {
		t.Fatal(err)
	}
	fw := m.Body[0].Children()[1]
	emb := fw.Embedded()
	if fw.ContentType != "message/rfc822" || len(emb) != 1 {
		t.Fatalf("part = %+v, embedded = %d", fw, len(emb))
	}
	if emb[0].Headers["From"] != "Carol <carol@example.com>" {
		t.Errorf("headers = %v", emb[0].Headers)
	}
	if s, ok := emb[0].Body[0].Text(); !ok || s != "This is the forwarded body." {
		t.Errorf("embedded body = %q", s)
	}
}

func TestShowMessageIncludeHTML(t *testing.T) {
	r := &cannedRunner{out: golden(t, "cid.json")}
	m, err := NewClient(r).ShowMessage(context.Background(), "cid-1@example.com", true)
	if err != nil {
		t.Fatal(err)
	}
	html := m.Body[0].Children()[0]
	if s, ok := html.Text(); !ok || !strings.Contains(s, "cid:logo@x") {
		t.Errorf("html = %q", s)
	}
	if png := m.Body[0].Children()[1]; png.ContentID != "logo@x" {
		t.Errorf("content-id = %q", png.ContentID)
	}
	if !strings.Contains(strings.Join(r.args[0], " "), "--include-html") {
		t.Errorf("args = %q", r.args[0])
	}
}

func TestShowMessageQuotesID(t *testing.T) {
	r := &cannedRunner{out: golden(t, "cid.json")}
	_, _ = NewClient(r).ShowMessage(context.Background(), `a"b@x`, false)
	args := r.args[0]
	if args[len(args)-1] != `id:"a""b@x"` || args[len(args)-2] != "--" {
		t.Errorf("args = %q", args)
	}
}

func TestShowMessageNotFound(t *testing.T) {
	r := &cannedRunner{out: golden(t, "empty.json")}
	if _, err := NewClient(r).ShowMessage(context.Background(), "nope@x", false); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v", err)
	}
}

func TestStreamPartArgs(t *testing.T) {
	r := &cannedRunner{stream: "bytes"}
	var sb strings.Builder
	if err := NewClient(r).StreamPart(context.Background(), "x@y", 3, &sb); err != nil || sb.String() != "bytes" {
		t.Fatalf("err = %v, out = %q", err, sb.String())
	}
	if got := strings.Join(r.args[0], " "); got != `show --format=raw --part=3 -- id:"x@y"` {
		t.Errorf("args = %q", got)
	}
	r.args = nil
	_ = NewClient(r).StreamRaw(context.Background(), "x@y", io.Discard)
	if got := strings.Join(r.args[0], " "); got != `show --format=raw -- id:"x@y"` {
		t.Errorf("raw args = %q", got)
	}
}
