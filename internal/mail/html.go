package mail

import (
	"bytes"
	"regexp"
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

const baseTag = `<base target="_blank"/>`

var (
	cssCIDRe = regexp.MustCompile(`(?i)url\(\s*(['"]?)\s*cid:([^'")\s]+)\s*['"]?\s*\)`)

	// Attributes that can hold a cid: URL.
	cidAttrs = map[string]bool{"src": true, "background": true, "href": true, "poster": true, "data": true, "lowsrc": true}

	// voidElements may not have children when rendered.
	voidElements = map[string]bool{"area": true, "base": true, "br": true, "col": true, "embed": true, "hr": true, "img": true,
		"input": true, "keygen": true, "link": true, "meta": true, "param": true, "source": true, "track": true, "wbr": true}
)

// PrepareHTML readies an email's HTML for the sandboxed iframe.
//
// It parses the HTML the way the frame will (scripting off, so <noscript>
// content is live markup) and works on that tree, so markup a tokenizer
// would see as text cannot hide from it. It rewrites cid: references with
// cidURL (unknown ones become about:blank), drops <base>, <meta
// http-equiv=refresh> and every <link> except rel=stylesheet (preconnect,
// dns-prefetch and similar open connections that CSP does not stop), turns
// <noscript> into <div> so its text cannot change meaning when re-parsed,
// and puts <base target="_blank"> first in <head> so links open in a new
// tab. The CSP and the iframe sandbox are what block scripts and remote
// loads; this is defence in depth against what they don't cover.
func PrepareHTML(src string, cidURL func(cid string) (string, bool)) string {
	doc, err := html.ParseWithOptions(strings.NewReader(src), html.ParseOptionEnableScripting(false))
	if err != nil {
		return "<html><head>" + baseTag + "</head><body></body></html>"
	}
	clean(doc, cidURL)
	if head := find(doc, atom.Head); head != nil {
		head.InsertBefore(&html.Node{Type: html.ElementNode, DataAtom: atom.Base, Data: "base",
			Attr: []html.Attribute{{Key: "target", Val: "_blank"}}}, head.FirstChild)
	}
	var out bytes.Buffer
	out.Grow(len(src) + 64)
	if err := html.Render(&out, doc); err != nil {
		return "<html><head>" + baseTag + "</head><body><p>This message could not be displayed.</p></body></html>"
	}
	return out.String()
}

// clean walks the tree below n, removing and rewriting nodes in place.
func clean(n *html.Node, cidURL func(string) (string, bool)) {
	for c := n.FirstChild; c != nil; {
		next := c.NextSibling
		switch {
		case c.Type == html.ElementNode && drop(c):
			n.RemoveChild(c)
		case c.Type == html.ElementNode:
			if c.Namespace == "" && c.Data == "noscript" {
				c.Data, c.DataAtom = "div", atom.Div
			}
			rewriteAttrs(c, cidURL)
			clean(c, cidURL)
			if voidElements[c.Data] && c.Namespace == "" {
				for c.FirstChild != nil {
					c.RemoveChild(c.FirstChild)
				}
			}
		case c.Type == html.TextNode && n.Type == html.ElementNode && n.Data == "style":
			c.Data = rewriteCSS(c.Data, cidURL)
		}
		c = next
	}
}

func find(n *html.Node, a atom.Atom) *html.Node {
	if n.Type == html.ElementNode && n.DataAtom == a && n.Namespace == "" {
		return n
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if f := find(c, a); f != nil {
			return f
		}
	}
	return nil
}

func attr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}

func drop(n *html.Node) bool {
	if n.Namespace != "" {
		return false
	}
	switch n.Data {
	case "base":
		return true
	case "meta":
		return strings.EqualFold(strings.TrimSpace(attr(n, "http-equiv")), "refresh")
	case "link":
		return strings.ToLower(strings.TrimSpace(attr(n, "rel"))) != "stylesheet"
	}
	return false
}

func resolveCID(cid string, cidURL func(string) (string, bool)) string {
	if u, ok := cidURL(cid); ok {
		return u
	}
	return "about:blank"
}

func rewriteAttrs(n *html.Node, cidURL func(string) (string, bool)) {
	for i, a := range n.Attr {
		v := strings.TrimSpace(a.Val)
		switch {
		case cidAttrs[a.Key] && len(v) >= 4 && strings.EqualFold(v[:4], "cid:"):
			n.Attr[i].Val = resolveCID(v[4:], cidURL)
		case a.Key == "style" && cssCIDRe.MatchString(a.Val):
			n.Attr[i].Val = rewriteCSS(a.Val, cidURL)
		}
	}
}

func rewriteCSS(css string, cidURL func(string) (string, bool)) string {
	return cssCIDRe.ReplaceAllStringFunc(css, func(m string) string {
		cid := cssCIDRe.FindStringSubmatch(m)[2]
		return `url("` + resolveCID(cid, cidURL) + `")`
	})
}
