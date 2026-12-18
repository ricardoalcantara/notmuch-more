package mail

import (
	"path"
	"strings"
	"unicode"
	"unicode/utf8"
)

const maxFilenameBytes = 150

// SanitizeFilename makes a sender-supplied attachment name safe for a
// download: no directory parts, no control or format characters (including
// bidi overrides), no quotes, backslashes or semicolons, no leading/trailing
// dots or spaces, at most 150 bytes (keeping the extension). Returns fallback
// when nothing usable is left.
func SanitizeFilename(name, fallback string) string {
	name = strings.ReplaceAll(name, `\`, "/")
	if i := strings.LastIndexByte(name, '/'); i >= 0 {
		name = name[i+1:]
	}
	var b strings.Builder
	for _, r := range name {
		if r == utf8.RuneError || unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == '"' || r == ';' {
			continue
		}
		b.WriteRune(r)
	}
	name = strings.Trim(b.String(), " .\t")
	if name == "" {
		return fallback
	}
	if len(name) > maxFilenameBytes {
		ext := path.Ext(name)
		if len(ext) > 20 {
			ext = ""
		}
		stem := name[:len(name)-len(ext)]
		limit := maxFilenameBytes - len(ext)
		for len(stem) > limit {
			_, size := utf8.DecodeLastRuneInString(stem)
			stem = stem[:len(stem)-size]
		}
		name = stem + ext
	}
	return name
}

// ContentDisposition builds an attachment header with an ASCII fallback
// filename and the RFC 5987 UTF-8 form.
func ContentDisposition(name string) string { return disposition("attachment", name) }

// InlineDisposition is ContentDisposition for a file the browser may show.
func InlineDisposition(name string) string { return disposition("inline", name) }

func disposition(kind, name string) string {
	var ascii, enc strings.Builder
	for _, r := range name {
		if r < 0x20 || r >= 0x7f || r == '"' || r == '\\' {
			ascii.WriteByte('_')
		} else {
			ascii.WriteRune(r)
		}
	}
	const hex = "0123456789ABCDEF"
	for i := 0; i < len(name); i++ {
		c := name[i]
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte("!#$&+-.^_`|~", c) >= 0 {
			enc.WriteByte(c)
		} else {
			enc.WriteByte('%')
			enc.WriteByte(hex[c>>4])
			enc.WriteByte(hex[c&15])
		}
	}
	return kind + `; filename="` + ascii.String() + `"; filename*=UTF-8''` + enc.String()
}
