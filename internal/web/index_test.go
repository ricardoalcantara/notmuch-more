package web

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/ricardoalcantara/notmuch-more/internal/nm"
)

// fakeNM answers notmuch calls for web tests.
type fakeNM struct {
	threads   int               // threads returned by search (capped by --limit)
	show      map[string][]byte // query -> show output
	err       error             // returned by every call when set
	stream    []byte            // written by Stream
	streamErr error             // returned by Stream after writing nothing
	mu        sync.Mutex
	calls     [][]string
}

func (f *fakeNM) record(args []string) {
	f.mu.Lock()
	f.calls = append(f.calls, args)
	f.mu.Unlock()
}

func (f *fakeNM) Run(_ context.Context, args []string, stdin io.Reader) ([]byte, error) {
	f.record(args)
	if f.err != nil {
		return nil, f.err
	}
	q := args[len(args)-1]
	switch {
	case args[0] == "search" && args[1] == "--output=tags":
		return []byte("attachment\nnew\nproton\nwork\nyahoo\n"), nil
	case args[0] == "search":
		limit := f.threads
		for _, a := range args {
			if strings.HasPrefix(a, "--limit=") {
				fmt.Sscanf(a, "--limit=%d", &limit)
			}
		}
		var out []nm.Thread
		for i := 0; i < min(limit, f.threads); i++ {
			out = append(out, nm.Thread{ID: fmt.Sprintf("%016x", i+1), Timestamp: int64(1797500000 - i*100), Matched: 1, Total: 2,
				Authors: "Ana Souza, Bob| Carol", Subject: fmt.Sprintf("Subject %d", i), Tags: []string{"attachment", "yahoo"}})
		}
		return json.Marshal(out)
	case args[0] == "count" && args[1] == "--batch":
		var b strings.Builder
		sc := bufio.NewScanner(stdin)
		for sc.Scan() {
			if strings.Contains(sc.Text(), "date:@") {
				b.WriteString("0\n") // keyset "already shown?" check: never
			} else {
				b.WriteString("7\n")
			}
		}
		return []byte(b.String()), nil
	case args[0] == "count":
		return []byte("42\n"), nil
	case args[0] == "show":
		if out, ok := f.show[q]; ok {
			return out, nil
		}
		return []byte("[]"), nil
	}
	return nil, fmt.Errorf("fakeNM: unexpected %q", args)
}

func (f *fakeNM) Stream(_ context.Context, args []string, w io.Writer) error {
	f.record(args)
	if f.err != nil {
		return f.err
	}
	if f.streamErr != nil {
		return f.streamErr
	}
	_, err := w.Write(f.stream)
	return err
}

func readGolden(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

var hrefRe = regexp.MustCompile(`<a[^>]*id="older"[^>]*href="([^"]*)"|<a[^>]*href="([^"]*)"[^>]*id="older"`)

func TestIndexEchoesQueryEscaped(t *testing.T) {
	f := &fakeNM{threads: 60}
	s := newTestServer(t, Config{}, f)
	q := `a"<script>ação`
	rec := do(s.Handler(), "GET", "/?q="+url.QueryEscape(q))
	if rec.Code != 200 {
		t.Fatalf("code %d: %s", rec.Code, rec.Body)
	}
	body := rec.Body.String()
	if strings.Contains(body, "<script>ação") {
		t.Fatal("query echoed unescaped")
	}
	if !strings.Contains(body, `value="a&#34;&lt;script&gt;ação"`) {
		t.Errorf("query not echoed in the search box")
	}
	m := hrefRe.FindStringSubmatch(body)
	if m == nil {
		t.Fatal("no Older link")
	}
	href := html.UnescapeString(m[1] + m[2])
	u, err := url.Parse(href)
	if err != nil {
		t.Fatal(err)
	}
	if got := u.Query().Get("q"); got != q {
		t.Errorf("Older link q = %q, want %q", got, q)
	}
	if u.Query().Get("before") == "" {
		t.Errorf("Older link has no cursor: %s", href)
	}
	// The query reached notmuch as one argument after "--".
	found := false
	for _, c := range f.calls {
		if c[0] == "search" && c[1] == "--format=json" {
			found = c[len(c)-1] == q && c[len(c)-2] == "--"
		}
	}
	if !found {
		t.Errorf("search not called with the query after --: %q", f.calls)
	}
}

func TestIndexListRows(t *testing.T) {
	s := newTestServer(t, Config{}, &fakeNM{threads: 3})
	body := do(s.Handler(), "GET", "/?q=tag:yahoo").Body.String()
	for _, want := range []string{"Subject 0", "Subject 2", `class="row`, "42 messages", `from:&#34;Ana Souza&#34;`} {
		if !strings.Contains(body, want) && !strings.Contains(html.UnescapeString(body), html.UnescapeString(want)) {
			t.Errorf("missing %q", want)
		}
	}
	if strings.Contains(body, `id="older"`) {
		t.Error("Older link on a short last page")
	}
}

func TestIndexBadThreadID404(t *testing.T) {
	s := newTestServer(t, Config{}, &fakeNM{threads: 1})
	for _, tid := range []string{"xyz", "000000000000001G", "thread:1"} {
		if rec := do(s.Handler(), "GET", "/?t="+url.QueryEscape(tid)); rec.Code != 404 {
			t.Errorf("t=%q: code %d", tid, rec.Code)
		}
	}
	// Valid id that does not exist.
	if rec := do(s.Handler(), "GET", "/?t=00000000000000ff"); rec.Code != 404 {
		t.Errorf("missing thread: code %d", rec.Code)
	}
}

func TestBusyPage(t *testing.T) {
	s := newTestServer(t, Config{}, &fakeNM{err: fmt.Errorf("%w: test", nm.ErrBusy)})
	rec := do(s.Handler(), "GET", "/?q=*")
	if rec.Code != 503 || !strings.Contains(rec.Body.String(), "The index is being updated, try again in a moment.") {
		t.Errorf("code %d body %s", rec.Code, rec.Body)
	}
}

func TestOtherErrorIsGeneric(t *testing.T) {
	s := newTestServer(t, Config{}, &fakeNM{err: &nm.ExecError{Stderr: "secret internal detail", Code: 1}})
	rec := do(s.Handler(), "GET", "/")
	if rec.Code != 500 || strings.Contains(rec.Body.String(), "secret internal detail") {
		t.Errorf("code %d body leaks stderr: %v", rec.Code, strings.Contains(rec.Body.String(), "secret"))
	}
}

func TestBadQueryShowsMessage(t *testing.T) {
	s := newTestServer(t, Config{}, &fakeNM{threads: 1})
	rec := do(s.Handler(), "GET", "/?q="+strings.Repeat("a", 1200))
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), "too long") {
		t.Errorf("code %d", rec.Code)
	}
}

func TestDateChipReplacesDateTerm(t *testing.T) {
	cases := []struct{ q, chip, want string }{
		{"from:x date:7days..", "date:today..", "from:x and date:today.."},
		{"from:x and date:7days..", "date:today..", "from:x and date:today.."},
		{"", "date:30days..", "date:30days.."},
		{"*", "date:30days..", "date:30days.."},
		{`date:"2024-01-01".. or tag:a`, "date:today..", "tag:a and date:today.."},
		{"tag:a or tag:b", "date:today..", "( tag:a or tag:b ) and date:today.."},
	}
	for _, c := range cases {
		if got := withDate(c.q, c.chip); got != c.want {
			t.Errorf("withDate(%q, %q) = %q, want %q", c.q, c.chip, got, c.want)
		}
	}
}

func TestSidebarFoldersSkipCurNewTmp(t *testing.T) {
	root := t.TempDir()
	for _, d := range []string{
		"yahoo/INBOX/cur", "yahoo/INBOX/new", "yahoo/INBOX/tmp",
		"yahoo/Compras/cur", "proton/Folders/Loja/cur", "proton/Folders/Loja/new",
		".notmuch/xapian", "proton/INBOX/cur/nested/cur", "yahoo/empty",
	} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	got := listFolders(root)
	want := []string{"proton/Folders/Loja", "proton/INBOX", "yahoo/Compras", "yahoo/INBOX"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("folders = %v, want %v", got, want)
	}
}

func TestSidebarRendered(t *testing.T) {
	root := t.TempDir()
	_ = os.MkdirAll(filepath.Join(root, "proton/Folders/Loja/cur"), 0o700)
	s := newTestServer(t, Config{MailRoot: root}, &fakeNM{threads: 1})
	body := html.UnescapeString(do(s.Handler(), "GET", "/").Body.String())
	for _, want := range []string{`q=tag:yahoo`, `q=tag:proton`, `q=tag:attachment`, `q=folder:"proton/Folders/Loja"`, `q=tag:work`} {
		if !strings.Contains(body, strings.ReplaceAll(want, `"`, "%22")) && !strings.Contains(body, want) {
			t.Errorf("sidebar missing %s", want)
		}
	}
	if strings.Contains(body, "q=tag:new") {
		t.Error("tag new listed")
	}
}

func TestPartialReturnsRowsOnly(t *testing.T) {
	s := newTestServer(t, Config{}, &fakeNM{threads: 60})
	body := do(s.Handler(), "GET", "/?partial=1&before=1797499000").Body.String()
	if strings.Contains(body, "<html") || strings.Contains(body, "<aside") || !strings.Contains(body, `class="row`) || !strings.Contains(body, `id="pager"`) {
		t.Errorf("partial body = %.300s", body)
	}
}

func TestReaderShowsSandboxedFrame(t *testing.T) {
	f := &fakeNM{threads: 1, show: map[string][]byte{"thread:0000000000000001": readGolden(t, "newsletter-thread.json")}}
	s := newTestServer(t, Config{}, f)
	body := do(s.Handler(), "GET", "/?t=0000000000000001").Body.String()
	m := regexp.MustCompile(`<iframe[^>]*>`).FindString(body)
	if m == "" {
		t.Fatalf("no iframe in reader")
	}
	if !strings.Contains(m, `sandbox="allow-popups allow-popups-to-escape-sandbox"`) || strings.Contains(m, "allow-scripts") || strings.Contains(m, "allow-same-origin") {
		t.Errorf("iframe sandbox wrong: %s", m)
	}
	enc := nm.EncodeMsgID("newsletter-1@example.com")
	if !strings.Contains(m, `src="/f/html/`+enc+`/3?exp=`) || !strings.Contains(m, "sig=") {
		t.Errorf("iframe src wrong: %s", m)
	}
	if !strings.Contains(body, "Show remote images") || !strings.Contains(body, "images=1") {
		t.Error("no remote-images link")
	}
	for _, want := range []string{"Example News", "news@example.com", "Weekly digest: layout test", "/raw/" + enc, "Plain text"} {
		if !strings.Contains(body, want) {
			t.Errorf("reader missing %q", want)
		}
	}
}

func TestReaderPlainTextToggle(t *testing.T) {
	f := &fakeNM{threads: 1, show: map[string][]byte{"thread:0000000000000001": readGolden(t, "newsletter-thread.json")}}
	s := newTestServer(t, Config{}, f)
	body := do(s.Handler(), "GET", "/?t=0000000000000001&text=1").Body.String()
	if strings.Contains(body, "<iframe") || !strings.Contains(body, `<a href="https://example.com/read" rel="noopener noreferrer" target="_blank">`) {
		t.Errorf("text view wrong: %.2000s", body)
	}
}

func TestThemeCookie(t *testing.T) {
	s := newTestServer(t, Config{}, &fakeNM{threads: 1})
	if body := do(s.Handler(), "GET", "/").Body.String(); !strings.Contains(body, `<html lang="en" class="dark">`) {
		t.Error("dark is not the default")
	}
	body := do(s.Handler(), "GET", "/", func(r *http.Request) { r.Header.Set("Cookie", "theme=light") }).Body.String()
	if !strings.Contains(body, `<html lang="en" class="light">`) {
		t.Error("light cookie ignored")
	}
}

func TestStaticServed(t *testing.T) {
	s := newTestServer(t, Config{}, &fakeNM{})
	rec := do(s.Handler(), "GET", "/static/app.js")
	if rec.Code != 200 || !strings.Contains(rec.Header().Get("Content-Type"), "javascript") || rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("app.js: %d %v", rec.Code, rec.Header())
	}
}

func TestBadQuerySyntaxPage(t *testing.T) {
	s := newTestServer(t, Config{}, &fakeNM{err: fmt.Errorf("%w: parsing query", nm.ErrBadQuery)})
	rec := do(s.Handler(), "GET", "/?q=foo+AND")
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), "could not be parsed") {
		t.Errorf("code %d body %.300s", rec.Code, rec.Body)
	}
}

func sidebarLabels(items []navItem) []string {
	var out []string
	for _, it := range items {
		out = append(out, it.Label+"="+it.Query)
	}
	return out
}

// Nothing about any particular mail setup is built in: with no account
// tags configured, every tag (but new/attachment) is an ordinary tag.
func TestSidebarNoAccountsByDefault(t *testing.T) {
	s := newTestServer(t, Config{}, &fakeNM{threads: 1})
	d, err := s.buildSidebar(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Accounts) != 0 {
		t.Errorf("accounts = %v", sidebarLabels(d.Accounts))
	}
	if got := strings.Join(sidebarLabels(d.Tags), " "); got != "proton=tag:proton work=tag:work yahoo=tag:yahoo" {
		t.Errorf("tags = %s", got)
	}
	body := do(s.Handler(), "GET", "/").Body.String()
	if strings.Contains(body, ">Accounts<") || strings.Contains(body, "acct-") {
		t.Error("accounts section or account pill rendered without MAILVIEW_ACCOUNT_TAGS")
	}
}

func TestSidebarAccountTags(t *testing.T) {
	s := newTestServer(t, Config{AccountTags: []string{"yahoo", "proton"}}, &fakeNM{threads: 1})
	d, err := s.buildSidebar(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(sidebarLabels(d.Accounts), " "); got != "Yahoo=tag:yahoo Proton=tag:proton" {
		t.Errorf("accounts = %s", got)
	}
	if got := strings.Join(sidebarLabels(d.Tags), " "); got != "work=tag:work" {
		t.Errorf("tags = %s", got)
	}
	body := do(s.Handler(), "GET", "/").Body.String()
	if !strings.Contains(body, `<span class="pill acct-0">yahoo</span>`) {
		t.Error("no account pill for yahoo")
	}
}

func TestLoadConfigAccountTags(t *testing.T) {
	t.Setenv("MAILVIEW_ACCOUNT_TAGS", "work, personal")
	if got := LoadConfig().AccountTags; len(got) != 2 || got[0] != "work" || got[1] != "personal" {
		t.Errorf("account tags = %q", got)
	}
}
