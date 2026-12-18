//go:build ignore

// mk-fixtures writes a small Maildir corpus for local development and the
// end-to-end checks: newsletter, hostile HTML, cid image, attachments,
// Unicode, quoted text, a thread, bulk mail for pagination and a message that
// shares its timestamp with another thread (page-boundary case).
//
//	go run testdata/mk-fixtures.go dev/mail
package main

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"mime"
	"mime/quotedprintable"
	"os"
	"path/filepath"
	"strings"
	"time"
)

var (
	root string
	seq  int
	now  = time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
)

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: mk-fixtures <maildir-root>")
		os.Exit(2)
	}
	root = os.Args[1]
	if _, err := os.Stat(root); err == nil {
		fmt.Fprintf(os.Stderr, "%s already exists; remove it first\n", root)
		os.Exit(1)
	}
	for _, f := range []string{"yahoo/INBOX", "yahoo/Compras", "proton/INBOX", "proton/Sent", "proton/Folders/Test"} {
		for _, sub := range []string{"cur", "new", "tmp"} {
			must(os.MkdirAll(filepath.Join(root, f, sub), 0o700))
		}
	}

	newsletter()
	malicious()
	cidImage()
	attachments()
	unicodeMail()
	quotedText()
	thread()
	attachmentOnly()
	forwarded()
	bulk()
	undated()
	trackerBypass()
	fmt.Printf("wrote %d messages under %s\n", seq, root)
}

func must(err error) {
	if err != nil {
		panic(err)
	}
}

type hdr struct{ k, v string }

// write stores one message; body is everything after the headers.
func write(folder string, date time.Time, msgID, from, to, subject string, extra []hdr, body string) {
	seq++
	var b strings.Builder
	fmt.Fprintf(&b, "From: %s\r\nTo: %s\r\nSubject: %s\r\nDate: %s\r\nMessage-ID: <%s>\r\nMIME-Version: 1.0\r\n",
		from, to, mime.QEncoding.Encode("utf-8", subject), date.Format(time.RFC1123Z), msgID)
	for _, h := range extra {
		fmt.Fprintf(&b, "%s: %s\r\n", h.k, h.v)
	}
	b.WriteString(body)
	name := fmt.Sprintf("%d.%d.fixture:2,S", date.Unix(), seq)
	must(os.WriteFile(filepath.Join(root, folder, "cur", name), []byte(strings.ReplaceAll(b.String(), "\r\n", "\n")), 0o600))
}

func ct(v string) hdr { return hdr{"Content-Type", v} }

func qp(s string) string {
	var buf bytes.Buffer
	w := quotedprintable.NewWriter(&buf)
	_, _ = w.Write([]byte(s))
	_ = w.Close()
	return buf.String()
}

func b64(data []byte) string {
	s := base64.StdEncoding.EncodeToString(data)
	var b strings.Builder
	for len(s) > 76 {
		b.WriteString(s[:76] + "\n")
		s = s[76:]
	}
	b.WriteString(s + "\n")
	return b.String()
}

func newsletter() {
	html := `<!DOCTYPE html>
<html><head><meta charset="utf-8"><title>Weekly</title>
<style>.btn{background:#2563eb;color:#fff;padding:10px 18px;border-radius:6px;text-decoration:none}</style>
<link rel="stylesheet" href="https://example.net/remote.css">
</head>
<body style="margin:0;background:#f3f4f6;font-family:Arial,sans-serif">
<table width="100%" cellpadding="0" cellspacing="0"><tr><td align="center">
 <table width="600" cellpadding="24" cellspacing="0" style="background:#ffffff;background-image:url('https://example.com/bg.png')">
  <tr><td><img src="https://example.com/header.png" width="552" height="120" alt="Header image"></td></tr>
  <tr><td><h1 style="color:#111827">Weekly digest</h1>
   <p style="color:#374151">Three columns below should sit side by side.</p></td></tr>
  <tr><td><table width="100%"><tr>
   <td width="33%" style="background:#fee2e2">Column A</td>
   <td width="33%" style="background:#dcfce7">Column B</td>
   <td width="33%" style="background:#dbeafe">Column C</td></tr></table></td></tr>
  <tr><td><a class="btn" href="https://example.com/read">Read more</a></td></tr>
  <tr><td><img src="https://example.com/px.gif" width="1" height="1" alt=""></td></tr>
 </table></td></tr></table>
</body></html>`
	body := "Content-Type: multipart/alternative; boundary=\"alt\"\n\n" +
		"--alt\nContent-Type: text/plain; charset=utf-8\n\nWeekly digest (plain text version).\nRead more: https://example.com/read\n" +
		"--alt\nContent-Type: text/html; charset=utf-8\nContent-Transfer-Encoding: quoted-printable\n\n" + qp(html) + "\n--alt--\n"
	write("yahoo/INBOX", now.Add(-2*time.Hour), "newsletter-1@example.com", "Example News <news@example.com>",
		"ricardo@example.org", "Weekly digest: layout test", nil, body)
}

func malicious() {
	html := `<html><head>
<meta http-equiv="refresh" content="0;url=https://example.org/refresh">
<link rel="preconnect" href="https://example.net">
<link rel="dns-prefetch" href="//prefetch.example.net">
<base href="https://example.org/base/">
<script>document.title='pwned'; fetch('https://example.org/script');</script>
</head><body>
<h1>Malicious test</h1>
<img src="x" onerror="fetch('https://example.org/onerror')">
<p><a href="javascript:alert(1)">javascript: link</a></p>
<p><a href="https://example.org/normal">normal link (should open a new tab)</a></p>
<iframe src="https://example.com/frame"></iframe>
<form action="https://example.com/form" method="post"><input name="x" value="y"><button>submit</button></form>
<object data="https://example.com/obj.swf"></object>
<video src="https://example.com/v.mp4" autoplay></video>
<div style="background:url(https://example.org/css-bg.png)">css background</div>
<svg onload="fetch('https://example.org/svg')"><circle r="5"/></svg>
</body></html>`
	write("yahoo/INBOX", now.Add(-3*time.Hour), "malicious-1@example.org", "Mallory <mallory@example.org>",
		"ricardo@example.org", "Malicious HTML test", []hdr{ct("text/html; charset=utf-8")}, "\n"+html+"\n")
}

func pngBytes() []byte {
	img := image.NewRGBA(image.Rect(0, 0, 48, 48))
	for y := 0; y < 48; y++ {
		for x := 0; x < 48; x++ {
			img.Set(x, y, color.RGBA{uint8(x * 5), 80, uint8(y * 5), 255})
		}
	}
	var buf bytes.Buffer
	must(png.Encode(&buf, img))
	return buf.Bytes()
}

func cidImage() {
	html := `<html><body><p>Inline logo below:</p><img src="cid:logo@x" alt="logo">
<div style="width:48px;height:48px;background:url(cid:logo@x)"></div></body></html>`
	body := "Content-Type: multipart/related; boundary=\"rel\"\n\n" +
		"--rel\nContent-Type: text/html; charset=utf-8\n\n" + html + "\n" +
		"--rel\nContent-Type: image/png; name=\"logo.png\"\nContent-Transfer-Encoding: base64\nContent-ID: <logo@x>\nContent-Disposition: inline; filename=\"logo.png\"\n\n" +
		b64(pngBytes()) + "--rel--\n"
	write("proton/INBOX", now.Add(-4*time.Hour), "cid-1@example.com", "Shop <shop@example.com>",
		"ricardo@example.org", "Inline cid image", nil, body)
}

func attachments() {
	pdf := []byte("%PDF-1.4\n1 0 obj<<>>endobj\ntrailer<<>>\n%%EOF\n")
	evil := []byte("<html><script>alert('evil')</script>evil attachment</html>")
	disp := mime.FormatMediaType("attachment", map[string]string{"filename": `../../evil".html`})
	body := "Content-Type: multipart/mixed; boundary=\"mix\"\n\n" +
		"--mix\nContent-Type: text/plain; charset=utf-8\n\nTwo attachments: a PDF and a hostile HTML file.\n" +
		"--mix\nContent-Type: application/pdf; name=\"relatório.pdf\"\nContent-Transfer-Encoding: base64\nContent-Disposition: attachment; filename*=UTF-8''relat%C3%B3rio.pdf\n\n" + b64(pdf) +
		"--mix\nContent-Type: text/html\nContent-Transfer-Encoding: base64\nContent-Disposition: " + disp + "\n\n" + b64(evil) +
		"--mix--\n"
	write("proton/INBOX", now.Add(-5*time.Hour), "attach-1@example.com", "Accountant <acct@example.com>",
		"ricardo@example.org", "Documents attached", nil, body)
}

func unicodeMail() {
	latin1 := []byte{}
	for _, r := range "Relatório de ação: São Paulo, coração, Ç.\n" {
		latin1 = append(latin1, byte(r))
	}
	write("yahoo/INBOX", now.Add(-6*time.Hour), "unicode-1@example.com", "José Ação <jose@example.com>",
		"ricardo@example.org", "Ação: relatório ✓",
		[]hdr{ct("text/plain; charset=iso-8859-1"), {"Content-Transfer-Encoding", "quoted-printable"}},
		"\n"+qp(string(latin1))+"\n")
}

func quotedText() {
	text := `Hi Ricardo,

See https://example.com/docs/page?a=1&b=2. Also <b>not bold</b>.

On Mon, someone wrote:
> First level quote
> with a link https://example.org/x
>> second level
>>> third level

Thanks!
`
	write("proton/Folders/Test", now.Add(-7*time.Hour), "quoted-1@example.com", "Ana <ana@example.com>",
		"ricardo@example.org", "Re: quoted text test", []hdr{ct("text/plain; charset=utf-8")}, "\n"+text)
}

func thread() {
	t0 := now.Add(-50 * time.Hour)
	write("proton/INBOX", t0, "thread-1@example.com", "Bob <bob@example.com>", "ricardo@example.org",
		"Planning the trip", []hdr{ct("text/plain; charset=utf-8")}, "\nShall we go in March?\n")
	write("proton/Sent", t0.Add(2*time.Hour), "thread-2@example.org", "Ricardo <ricardo@example.org>", "bob@example.com",
		"Re: Planning the trip", []hdr{ct("text/plain; charset=utf-8"), {"In-Reply-To", "<thread-1@example.com>"}, {"References", "<thread-1@example.com>"}},
		"\nMarch works.\n\n> Shall we go in March?\n")
	write("proton/INBOX", t0.Add(26*time.Hour), "thread-3@example.com", "Bob <bob@example.com>", "ricardo@example.org",
		"Re: Planning the trip", []hdr{ct("text/plain; charset=utf-8"), {"In-Reply-To", "<thread-2@example.org>"}, {"References", "<thread-1@example.com> <thread-2@example.org>"}},
		"\nGreat, booking now.\n\n> March works.\n")
}

func attachmentOnly() {
	body := "Content-Type: multipart/mixed; boundary=\"mix\"\n\n" +
		"--mix\nContent-Type: application/octet-stream; name=\"data.bin\"\nContent-Transfer-Encoding: base64\nContent-Disposition: attachment; filename=\"data.bin\"\n\n" +
		b64(bytes.Repeat([]byte{1, 2, 3, 4}, 300)) + "--mix--\n"
	write("yahoo/Compras", now.Add(-8*time.Hour), "attonly-1@example.com", "Scanner <scan@example.com>",
		"ricardo@example.org", "Attachment only, no body", nil, body)
}

func forwarded() {
	inner := "From: Carol <carol@example.com>\nTo: someone@example.com\nSubject: Original message\nDate: " +
		now.Add(-100*time.Hour).Format(time.RFC1123Z) + "\nContent-Type: text/plain; charset=utf-8\n\nThis is the forwarded body.\n"
	body := "Content-Type: multipart/mixed; boundary=\"fw\"\n\n" +
		"--fw\nContent-Type: text/plain; charset=utf-8\n\nForwarding this.\n" +
		"--fw\nContent-Type: message/rfc822\nContent-Disposition: inline\n\n" + inner + "--fw--\n"
	write("yahoo/INBOX", now.Add(-9*time.Hour), "fwd-1@example.com", "Dave <dave@example.com>",
		"ricardo@example.org", "Fwd: Original message", nil, body)
}

// bulk writes 120 single-message threads spaced 6 days apart, plus two
// messages that reuse bulk #60's exact timestamp: one in a separate thread and
// one as a reply to a much older bulk message (thread spanning the boundary).
func bulk() {
	var t60 time.Time
	for i := 0; i < 120; i++ {
		d := now.Add(-time.Duration(10+i*6*24) * time.Hour)
		if i == 60 {
			t60 = d
		}
		folder := "yahoo/INBOX"
		if i%3 == 0 {
			folder = "yahoo/Compras"
		}
		write(folder, d, fmt.Sprintf("bulk-%03d@example.com", i), fmt.Sprintf("Sender %d <sender%d@example.com>", i%7, i%7),
			"ricardo@example.org", fmt.Sprintf("Bulk message %03d", i), []hdr{ct("text/plain; charset=utf-8")},
			fmt.Sprintf("\nBulk body %d.\n", i))
	}
	write("yahoo/INBOX", t60, "twin-1@example.com", "Twin <twin@example.com>", "ricardo@example.org",
		"Same second as bulk 060", []hdr{ct("text/plain; charset=utf-8")}, "\nTwin.\n")
	write("yahoo/INBOX", t60, "span-1@example.com", "Span <span@example.com>", "ricardo@example.org",
		"Re: Bulk message 110", []hdr{ct("text/plain; charset=utf-8"), {"In-Reply-To", "<bulk-110@example.com>"}, {"References", "<bulk-110@example.com>"}},
		"\nReply at the boundary second to a much older message.\n")
}

// undated mail gets timestamp 0 in notmuch and sorts last: it must still be
// reachable through "Older".
func undated() {
	for i, date := range []string{"", "Date: not a date\n", "Date: 01 Jan 1970 00:00:00 +0100\n"} {
		seq++
		msg := fmt.Sprintf("From: Nodate <nodate@example.com>\nTo: ricardo@example.org\nSubject: Undated %d\n%sMessage-ID: <undated-%d@example.com>\n"+
			"Content-Type: text/plain; charset=utf-8\n\nNo usable Date header.\n", i, date, i)
		name := fmt.Sprintf("0.%d.fixture:2,S", seq)
		must(os.WriteFile(filepath.Join(root, "yahoo/INBOX", "cur", name), []byte(msg), 0o600))
	}
}

// trackerBypass hides prefetch-type links where a tokenizer sees only text
// but the scripting-off frame sees markup. Nothing may contact port 9901.
func trackerBypass() {
	html := `<html><head><noscript><link rel="preconnect" href="http://127.0.0.2:9901/"></noscript></head><body>
<p>Tracker bypass test: nothing may connect to 127.0.0.2:9901 or 127.0.0.3:9901.</p>
<svg><style></svg><link rel="preconnect" href="http://127.0.0.3:9901/"></style>
<noscript>&lt;link rel=dns-prefetch href=//tracker.invalid&gt;</noscript></body></html>`
	write("yahoo/INBOX", time.Now().Add(-90*time.Minute), "bypass-1@example.org", "Tracker <t@example.org>", "ricardo@example.org",
		"Tracker bypass test", []hdr{ct("text/html; charset=utf-8")}, "\n"+html+"\n")
}
