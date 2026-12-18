package web

import (
	"net/mail"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/ricardoalcantara/notmuch-more/internal/nm"
)

var (
	dateTermRe = regexp.MustCompile(`(?i)(?:^|\s)date:(?:"[^"]*"\S*|\([^)]*\)|\S+)`)
	edgeOpRe   = regexp.MustCompile(`(?i)^(?:and|or|xor)\s+|\s+(?:and|or|xor|not)$`)
	orRe       = regexp.MustCompile(`(?i)(?:^|\s)(?:or|xor)\s`)
)

// withDate replaces any date: term in q with chip, ANDed with the rest.
func withDate(q, chip string) string {
	rest := strings.TrimSpace(dateTermRe.ReplaceAllString(q, " "))
	for {
		next := strings.TrimSpace(edgeOpRe.ReplaceAllString(rest, ""))
		if next == rest {
			break
		}
		rest = next
	}
	switch {
	case rest == "" || rest == "*":
		return chip
	case orRe.MatchString(rest):
		return "( " + rest + " ) and " + chip
	default:
		return rest + " and " + chip
	}
}

var chipDefs = []struct{ Label, Term string }{
	{"Today", "date:today.."},
	{"7 days", "date:7days.."},
	{"30 days", "date:30days.."},
	{"This year", "date:this_year.."},
}

type chip struct {
	Label, Href string
	Active      bool
}

func dateChips(q string) []chip {
	out := make([]chip, len(chipDefs))
	for i, c := range chipDefs {
		out[i] = chip{Label: c.Label, Href: listURL(withDate(q, c.Term), nm.Cursor{}, ""), Active: strings.Contains(q, c.Term)}
	}
	return out
}

// qesc escapes a query-string value but keeps : @ / , readable (all are
// allowed in a URL query), so search URLs stay legible in the address bar.
var qescFix = strings.NewReplacer("%3A", ":", "%40", "@", "%2F", "/", "%2C", ",")

func qesc(s string) string { return qescFix.Replace(url.QueryEscape(s)) }

// listURL builds "/?q=…[&before=…&seen=…][&t=…]".
func listURL(q string, cur nm.Cursor, tid string) string {
	var parts []string
	if q != "" {
		parts = append(parts, "q="+qesc(q))
	}
	if cur.Set {
		parts = append(parts, "before="+itoa64(cur.Before))
		if len(cur.Seen) > 0 {
			parts = append(parts, "seen="+strings.Join(cur.Seen, ","))
		}
	}
	if tid != "" {
		parts = append(parts, "t="+tid)
	}
	if len(parts) == 0 {
		return "/"
	}
	return "/?" + strings.Join(parts, "&")
}

func searchURL(q string) string { return listURL(q, nm.Cursor{}, "") }

func itoa64(n int64) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b [20]byte
	i := len(b)
	for ; n > 0; n /= 10 {
		i--
		b[i] = byte('0' + n%10)
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}

// shortDate formats a list date: time today, weekday within 6 days,
// day+month this year, otherwise the full date.
func shortDate(ts int64, now time.Time) string {
	t := time.Unix(ts, 0).In(now.Location())
	y1, m1, d1 := t.Date()
	y2, m2, d2 := now.Date()
	switch {
	case y1 == y2 && m1 == m2 && d1 == d2:
		return t.Format("15:04")
	case now.Sub(t) < 6*24*time.Hour && t.Before(now):
		return t.Format("Mon 15:04")
	case y1 == y2:
		return t.Format("2 Jan")
	default:
		return t.Format("2006-01-02")
	}
}

func fullDate(ts int64, loc *time.Location) string {
	return time.Unix(ts, 0).In(loc).Format("Mon, 2 Jan 2006 15:04")
}

type link struct{ Text, Href, Query string }

// authorLinks splits notmuch's authors string ("A, B| C") into from:"name" searches.
func authorLinks(authors string) []link {
	seen := map[string]bool{}
	var out []link
	for _, a := range strings.FieldsFunc(authors, func(r rune) bool { return r == ',' || r == '|' }) {
		a = strings.TrimSpace(a)
		if a == "" || seen[a] {
			continue
		}
		seen[a] = true
		q := nm.QuoteTerm("from", a)
		out = append(out, link{Text: a, Href: searchURL(q), Query: q})
	}
	return out
}

// addressLinks parses an address header into from:<address> searches,
// falling back to the raw text when it does not parse.
func addressLinks(h string) ([]link, string) {
	if strings.TrimSpace(h) == "" {
		return nil, ""
	}
	list, err := mail.ParseAddressList(h)
	if err != nil {
		return nil, h
	}
	out := make([]link, 0, len(list))
	for _, a := range list {
		text := a.Address
		if a.Name != "" {
			text = a.Name + " <" + a.Address + ">"
		}
		q := nm.QuoteTerm("from", a.Address)
		out = append(out, link{Text: text, Href: searchURL(q), Query: q})
	}
	return out, ""
}

// displayName returns the name (or address) of the first address in h.
func displayName(h string) string {
	if a, err := mail.ParseAddress(h); err == nil {
		if a.Name != "" {
			return a.Name
		}
		return a.Address
	}
	return strings.TrimSpace(h)
}

// snippet returns the first non-quoted text of body, collapsed, up to n runes.
func snippet(body string, n int) string {
	var parts []string
	for _, l := range strings.Split(body, "\n") {
		l = strings.TrimSpace(l)
		if l == "" || strings.HasPrefix(l, ">") {
			continue
		}
		parts = append(parts, l)
		if len(parts) > 8 {
			break
		}
	}
	s := strings.Join(strings.Fields(strings.Join(parts, " ")), " ")
	if utf8.RuneCountInString(s) > n {
		r := []rune(s)
		s = string(r[:n]) + "…"
	}
	return s
}
