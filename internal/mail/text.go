package mail

import (
	"html"
	"html/template"
	"regexp"
	"strconv"
	"strings"
)

var (
	urlRe   = regexp.MustCompile("https?://[^\\s<>\"'`]+")
	quoteRe = regexp.MustCompile(`^[ \t]*>[> \t]*`)
)

// RenderText turns a plain-text body into safe HTML: everything escaped,
// http(s) URLs linked (opening in a new tab, no referrer), quoted lines
// wrapped in <span class="quote qN"> by depth (capped at 3).
func RenderText(s string) template.HTML {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	var b strings.Builder
	b.WriteString(`<pre class="mailtext">`)
	for i, line := range strings.Split(s, "\n") {
		if i > 0 {
			b.WriteByte('\n')
		}
		depth := 0
		if m := quoteRe.FindString(line); m != "" {
			depth = min(strings.Count(m, ">"), 3)
		}
		if depth > 0 {
			b.WriteString(`<span class="quote q` + strconv.Itoa(depth) + `">`)
		}
		linkify(&b, line)
		if depth > 0 {
			b.WriteString(`</span>`)
		}
	}
	b.WriteString(`</pre>`)
	return template.HTML(b.String())
}

func linkify(b *strings.Builder, line string) {
	last := 0
	for _, loc := range urlRe.FindAllStringIndex(line, -1) {
		start, end := loc[0], trimURLEnd(line[loc[0]:loc[1]])+loc[0]
		b.WriteString(html.EscapeString(line[last:start]))
		u := html.EscapeString(line[start:end])
		b.WriteString(`<a href="` + u + `" rel="noopener noreferrer" target="_blank">` + u + `</a>`)
		last = end
	}
	b.WriteString(html.EscapeString(line[last:]))
}

// trimURLEnd returns the length of u without trailing punctuation that is
// almost always sentence text, keeping a ')' that closes a '(' inside the URL.
func trimURLEnd(u string) int {
	for len(u) > 0 {
		c := u[len(u)-1]
		switch {
		case strings.IndexByte(".,;:!?]}*", c) >= 0:
			u = u[:len(u)-1]
		case c == ')' && strings.Count(u, "(") < strings.Count(u, ")"):
			u = u[:len(u)-1]
		default:
			return len(u)
		}
	}
	return 0
}
