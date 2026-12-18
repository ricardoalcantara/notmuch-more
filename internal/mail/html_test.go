package mail

import (
	"strings"
	"testing"

	"golang.org/x/net/html"
)

func cidFn(cid string) (string, bool) {
	if cid == "logo@x" {
		return "http://h:8080/f/part/abc/5?exp=9&sig=Zz", true
	}
	return "", false
}

// attrs parses out the way the sandboxed frame does (scripting off) and
// returns every value of attribute key on elements named tag.
func attrs(t *testing.T, out, tag, key string) []string {
	t.Helper()
	doc, err := html.ParseWithOptions(strings.NewReader(out), html.ParseOptionEnableScripting(false))
	if err != nil {
		t.Fatal(err)
	}
	var vals []string
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode && n.Data == tag {
			for _, a := range n.Attr {
				if a.Key == key {
					vals = append(vals, a.Val)
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	return vals
}

func TestCIDRewrite(t *testing.T) {
	out := PrepareHTML(`<p><img src="cid:logo@x" alt=a><img src=" CID:logo@x "><div style="width:4px;background:url(cid:logo@x)">x</div>`, cidFn)
	srcs := attrs(t, out, "img", "src")
	if len(srcs) != 2 || srcs[0] != "http://h:8080/f/part/abc/5?exp=9&sig=Zz" || srcs[1] != srcs[0] {
		t.Errorf("img src = %q\n%s", srcs, out)
	}
	styles := attrs(t, out, "div", "style")
	if len(styles) != 1 || styles[0] != `width:4px;background:url("http://h:8080/f/part/abc/5?exp=9&sig=Zz")` {
		t.Errorf("style = %q", styles)
	}
}

func TestCIDUnknownBecomesBlank(t *testing.T) {
	out := PrepareHTML(`<img src="cid:other@y"><td background="cid:nope">`, cidFn)
	if srcs := attrs(t, out, "img", "src"); len(srcs) != 1 || srcs[0] != "about:blank" {
		t.Errorf("src = %q", srcs)
	}
	if strings.Contains(out, "cid:") {
		t.Errorf("cid left in output: %s", out)
	}
}

func TestStyleBlockCID(t *testing.T) {
	out := PrepareHTML(`<style>.a{background:url( 'cid:logo@x' )} p > a {color:red}</style><p class=a>x`, cidFn)
	if !strings.Contains(out, `.a{background:url("http://h:8080/f/part/abc/5?exp=9&sig=Zz")} p > a {color:red}`) {
		t.Errorf("style block = %s", out)
	}
}

func TestBaseAfterDoctypeAndHead(t *testing.T) {
	out := PrepareHTML("<!DOCTYPE html>\n<html><head><title>x</title></head><body>hi</body></html>", cidFn)
	if !strings.HasPrefix(out, "<!DOCTYPE html>") {
		t.Errorf("doctype not first: %s", out)
	}
	if !strings.Contains(out, `<head><base target="_blank"/><title>`) {
		t.Errorf("base not right after head: %s", out)
	}
}

// The parser always creates a <head>, so <base> is always its first child.
func TestBaseWithoutHead(t *testing.T) {
	for in, prefix := range map[string]string{
		"<!doctype html><p>x</p>": `<!DOCTYPE html><html><head><base target="_blank"/></head><body><p>x</p>`,
		"<p>x</p>":                `<html><head><base target="_blank"/></head><body><p>x</p>`,
		"":                        `<html><head><base target="_blank"/></head><body></body></html>`,
	} {
		if out := PrepareHTML(in, cidFn); !strings.HasPrefix(out, prefix) {
			t.Errorf("%q -> %s", in, out)
		}
	}
}

func TestStripsMetaRefreshAndPreconnect(t *testing.T) {
	out := PrepareHTML(`<head><meta http-equiv="Refresh" content="0;url=https://e.org"><meta charset="utf-8">
<link rel="preconnect" href="https://e.net"><link rel="DNS-Prefetch" href="//p.e.net"><link rel="prefetch" href="/a">
<link rel="preload" href="/b"><link rel="prerender" href="/c"><link rel="stylesheet" href="https://e.net/s.css"></head>`, cidFn)
	for _, bad := range []string{"Refresh", "e.org", "preconnect", "DNS-Prefetch", "prefetch", "preload", "prerender"} {
		if strings.Contains(out, bad) {
			t.Errorf("%q survived: %s", bad, out)
		}
	}
	if !strings.Contains(out, `charset="utf-8"`) || !strings.Contains(out, "stylesheet") {
		t.Errorf("harmless tags dropped: %s", out)
	}
}

func TestDropsExistingBase(t *testing.T) {
	out := PrepareHTML(`<html><head><base href="https://evil.example/"><BASE target=_top></head><body><a href="x">x</a></body></html>`, cidFn)
	if strings.Count(strings.ToLower(out), "<base") != 1 || strings.Contains(out, "evil.example") || strings.Contains(out, "_top") {
		t.Errorf("existing base kept: %s", out)
	}
}

func TestKeepsMarkupOtherwise(t *testing.T) {
	out := PrepareHTML(`<table width="600" style="color:#111"><tr><td>A &amp; B &lt;c&gt;</td></tr></table><!-- note -->`, cidFn)
	for _, want := range []string{`<table width="600" style="color:#111">`, `<td>A &amp; B &lt;c&gt;</td>`, `<!-- note -->`} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in %s", want, out)
		}
	}
}

func TestMalformedHTMLDoesNotPanic(t *testing.T) {
	for _, in := range []string{
		"<div><span><p>unclosed",
		"<scr<script>ipt>alert(1)</script>",
		"<img src=cid:", `<img src="cid:logo@x`, "<style>url(cid:", "<head", "</head><head><head>",
		"\x00\xff\xfe<p>", strings.Repeat("<div>", 5000),
	} {
		out := PrepareHTML(in, cidFn)
		if !strings.Contains(out, `<base target="_blank"/>`) {
			t.Errorf("no base for %q", in)
		}
	}
}

// The frame parses with scripting off, so <noscript> content is live markup
// there; a tokenizer that treats it as raw text would miss these.
func TestNoscriptPreconnectDropped(t *testing.T) {
	for _, in := range []string{
		`<noscript><link rel="preconnect" href="https://tracker.example/"></noscript>`,
		`<svg><style></svg><link rel="preconnect" href="https://tracker.example/"></style>`,
		`<noscript>&lt;link rel=preconnect href=https://tracker.example/&gt;</noscript>`,
		`<math><style></math><link rel=dns-prefetch href=//tracker.example></style>`,
	} {
		out := PrepareHTML(in, cidFn)
		if hrefs := attrs(t, out, "link", "href"); len(hrefs) != 0 {
			t.Errorf("%s\n -> link survived: %q\n%s", in, hrefs, out)
		}
	}
}

// Only rel=stylesheet links are kept (and CSP blocks their fetch anyway).
func TestOnlyStylesheetLinksKept(t *testing.T) {
	out := PrepareHTML(`<head><link rel="icon" href="https://e.net/i.png"><link rel="alternate" href="https://e.net/feed">
<link rel="next" href="https://e.net/2"><link rel="stylesheet" href="https://e.net/s.css"></head>`, cidFn)
	if hrefs := attrs(t, out, "link", "href"); len(hrefs) != 1 || hrefs[0] != "https://e.net/s.css" {
		t.Errorf("links = %q\n%s", hrefs, out)
	}
}
