package mail

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestSanitizeFilename(t *testing.T) {
	cases := []struct{ in, want string }{
		{"../../etc/passwd", "passwd"},
		{`a"b.html`, "ab.html"},
		{`..\..\win.ini`, "win.ini"},
		{`../../evil".html`, "evil.html"},
		{"relatório.pdf", "relatório.pdf"},
		{"", "part-3.bin"},
		{"..", "part-3.bin"},
		{"  . ", "part-3.bin"},
		{"semi;colon.txt", "semicolon.txt"},
	}
	for _, c := range cases {
		if got := SanitizeFilename(c.in, "part-3.bin"); got != c.want {
			t.Errorf("SanitizeFilename(%q) = %q, want %q", c.in, got, c.want)
		}
	}
	if got := SanitizeFilename("x\r\nSet-Cookie: y\x00z\x7f", "f"); strings.ContainsAny(got, "\r\n\x00\x7f") {
		t.Errorf("control chars kept: %q", got)
	}
	long := SanitizeFilename(strings.Repeat("ç", 300)+".pdf", "f")
	if len(long) > 150 || !utf8.ValidString(long) || !strings.HasSuffix(long, ".pdf") {
		t.Errorf("long name: %d bytes, valid=%v, %q", len(long), utf8.ValidString(long), long[len(long)-8:])
	}
}

func TestContentDispositionUnicode(t *testing.T) {
	got := ContentDisposition("Ação.pdf")
	want := `attachment; filename="A__o.pdf"; filename*=UTF-8''A%C3%A7%C3%A3o.pdf`
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	if got := ContentDisposition("a b'c.txt"); got != `attachment; filename="a b'c.txt"; filename*=UTF-8''a%20b%27c.txt` {
		t.Errorf("got %s", got)
	}
}

func TestInlineDisposition(t *testing.T) {
	if got := InlineDisposition("Ação.pdf"); got != `inline; filename="A__o.pdf"; filename*=UTF-8''A%C3%A7%C3%A3o.pdf` {
		t.Errorf("got %q", got)
	}
}
