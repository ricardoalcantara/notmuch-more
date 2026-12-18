// Package mail turns notmuch's MIME part tree into what the reader shows:
// which part is the body, which parts are attachments, cid references, and
// safe HTML for plain text.
package mail

import (
	"fmt"
	"strings"

	"github.com/ricardoalcantara/notmuch-more/internal/nm"
)

// View is what the reader needs to show one message. Part ids are notmuch
// part numbers; 0 means "none".
type View struct {
	HTMLPart    int
	TextPart    int
	Text        string // plain-text body (first inline text/plain plus later inline text/plain parts)
	Attachments []Attachment
	CIDs        map[string]int // Content-ID (without <>) -> part id
	Embedded    []EmbeddedView // message/rfc822 parts
	inline      []Attachment   // inline cid parts, sorted out in Analyze
}

// Attachment is one downloadable part.
type Attachment struct {
	Part int
	Name string // as given by the sender; sanitize before use in headers
	Type string
	Size int64 // estimated decoded size
}

// EmbeddedView is a forwarded message (message/rfc822 part).
type EmbeddedView struct {
	Part    int
	Headers map[string]string
	View    View
}

// Analyze walks a message body and picks the parts to show.
func Analyze(body []nm.Part) View {
	v := View{CIDs: map[string]int{}}
	for _, p := range body {
		v.walk(p)
	}
	// Inline parts with a Content-ID are hidden only when they are images
	// the HTML body can show; anything else stays reachable in the list.
	for _, a := range v.inline {
		if v.HTMLPart == 0 || !strings.HasPrefix(a.Type, "image/") {
			v.Attachments = append(v.Attachments, a)
		}
	}
	v.inline = nil
	return v
}

func (v *View) walk(p nm.Part) {
	ct := strings.ToLower(strings.TrimSpace(p.ContentType))
	switch {
	case strings.HasPrefix(ct, "multipart/"):
		for _, k := range p.Children() {
			v.walk(k)
		}
		return
	case ct == "message/rfc822":
		emb := p.Embedded()
		name := p.Filename
		if name == "" {
			name = "message.eml"
			if len(emb) > 0 && strings.TrimSpace(emb[0].Headers["Subject"]) != "" {
				name = strings.TrimSpace(emb[0].Headers["Subject"]) + ".eml"
			}
		}
		v.Attachments = append(v.Attachments, Attachment{Part: p.ID, Name: name, Type: ct, Size: DecodedSize(p)})
		for _, m := range emb {
			v.Embedded = append(v.Embedded, EmbeddedView{Part: p.ID, Headers: m.Headers, View: Analyze(m.Body)})
		}
		return
	}

	if cid := strings.Trim(strings.TrimSpace(p.ContentID), "<>"); cid != "" {
		v.CIDs[cid] = p.ID
	}
	attached := strings.EqualFold(strings.TrimSpace(p.Disposition), "attachment")
	if !attached {
		switch ct {
		case "text/html":
			if v.HTMLPart == 0 {
				v.HTMLPart = p.ID
				return
			}
		case "text/plain":
			s, _ := p.Text()
			if v.TextPart == 0 {
				v.TextPart, v.Text = p.ID, s
				return
			}
			if s != "" {
				v.Text += "\n\n" + s
			}
			return
		}
		if p.ContentID != "" && !strings.HasPrefix(ct, "text/") {
			// Maybe an image the HTML shows via cid:; decided in Analyze.
			v.inline = append(v.inline, Attachment{Part: p.ID, Name: p.Filename, Type: ct, Size: DecodedSize(p)})
			return
		}
	}
	v.Attachments = append(v.Attachments, Attachment{Part: p.ID, Name: p.Filename, Type: ct, Size: DecodedSize(p)})
}

// DecodedSize estimates the decoded size from notmuch's content-length, which
// is the encoded size. Base64 bodies use 76-character lines plus a newline,
// so decoded ≈ encoded × 76/77 × 3/4 = encoded × 57/77.
func DecodedSize(p nm.Part) int64 {
	if strings.EqualFold(p.Encoding, "base64") {
		return p.Length * 57 / 77
	}
	return p.Length
}

// HumanSize formats a byte count with binary units.
func HumanSize(n int64) string {
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	f := float64(n) / 1024
	for _, unit := range []string{"KB", "MB", "GB"} {
		if f < 1024 || unit == "GB" {
			return fmt.Sprintf("%.1f %s", f, unit)
		}
		f /= 1024
	}
	return ""
}
