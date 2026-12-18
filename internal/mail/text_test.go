package mail

import (
	"strings"
	"testing"
)

func TestRenderTextEscapesAndLinks(t *testing.T) {
	out := string(RenderText("<b>x</b> https://a.b/c?d=1&e=2.\n> quoted"))
	if strings.Contains(out, "<b>") {
		t.Errorf("HTML not escaped: %s", out)
	}
	if !strings.Contains(out, `<a href="https://a.b/c?d=1&amp;e=2" rel="noopener noreferrer" target="_blank">https://a.b/c?d=1&amp;e=2</a>.`) {
		t.Errorf("link wrong (trailing dot must stay outside): %s", out)
	}
	if !strings.Contains(out, `<span class="quote q1">&gt; quoted</span>`) {
		t.Errorf("quote not styled: %s", out)
	}
	if !strings.HasPrefix(out, `<pre class="mailtext">`) || !strings.HasSuffix(out, "</pre>") {
		t.Errorf("wrapper: %s", out)
	}
}

func TestRenderTextQuoteDepth(t *testing.T) {
	out := string(RenderText(">> two\n> > two spaced\n>>>> four\nplain"))
	for _, want := range []string{`<span class="quote q2">&gt;&gt; two</span>`, `<span class="quote q2">&gt; &gt; two spaced</span>`, `<span class="quote q3">&gt;&gt;&gt;&gt; four</span>`, "\nplain"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in %s", want, out)
		}
	}
}

func TestRenderTextNoJavascriptLinks(t *testing.T) {
	out := string(RenderText(`javascript:alert(1) data:text/html,<x> "https://ok.example/a"`))
	if strings.Contains(out, `href="javascript`) || strings.Contains(out, `href="data`) {
		t.Errorf("unsafe link: %s", out)
	}
	if !strings.Contains(out, `href="https://ok.example/a"`) {
		t.Errorf("quoted URL not linked cleanly: %s", out)
	}
}

func TestRenderTextParenTrim(t *testing.T) {
	out := string(RenderText("(see https://x.example/p)"))
	if !strings.Contains(out, `href="https://x.example/p"`) || !strings.Contains(out, "</a>)") {
		t.Errorf("paren handling: %s", out)
	}
}
