package web

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/ricardoalcantara/notmuch-more/internal/nm"
)

const sidebarTTL = 60 * time.Second

type navItem struct {
	Label  string
	Query  string
	Href   string
	Count  int
	Active bool
}

type navGroup struct {
	Title string
	Items []navItem
}

type sidebarData struct {
	Accounts    []navItem
	Folders     []navGroup
	Tags        []navItem
	Attachments navItem
}

type sidebarCache struct {
	mu   sync.Mutex
	at   time.Time
	data *sidebarData
}

// accountLabel capitalizes an account tag for the sidebar.
func accountLabel(tag string) string {
	r, n := utf8.DecodeRuneInString(tag)
	return string(unicode.ToUpper(r)) + tag[n:]
}

var plainTagRe = regexp.MustCompile(`^[A-Za-z0-9_.\-]+$`)

func tagQuery(t string) string {
	if plainTagRe.MatchString(t) {
		return "tag:" + t
	}
	return nm.QuoteTerm("tag", t)
}

// sidebar returns the cached sidebar with Active set for query q.
func (s *Server) sidebar(ctx context.Context, q string) (*sidebarData, error) {
	s.side.mu.Lock()
	data := s.side.data
	fresh := data != nil && s.now().Sub(s.side.at) < sidebarTTL
	s.side.mu.Unlock()
	if !fresh {
		d, err := s.buildSidebar(ctx)
		if err != nil {
			if data == nil {
				return nil, err
			}
			// Keep showing the stale sidebar (e.g. index busy).
		} else {
			data = d
			s.side.mu.Lock()
			s.side.data, s.side.at = d, s.now()
			s.side.mu.Unlock()
		}
	}
	out := *data
	mark := func(items []navItem) []navItem {
		c := append([]navItem(nil), items...)
		for i := range c {
			c[i].Active = c[i].Query == q
		}
		return c
	}
	out.Accounts = mark(data.Accounts)
	out.Tags = mark(data.Tags)
	out.Attachments.Active = data.Attachments.Query == q
	out.Folders = make([]navGroup, len(data.Folders))
	for i, g := range data.Folders {
		out.Folders[i] = navGroup{Title: g.Title, Items: mark(g.Items)}
	}
	return &out, nil
}

func (s *Server) buildSidebar(ctx context.Context) (*sidebarData, error) {
	tags, err := s.nm.Tags(ctx)
	if err != nil {
		return nil, err
	}
	d := &sidebarData{}
	var items []*navItem
	add := func(it *navItem) { it.Href = searchURL(it.Query); items = append(items, it) }

	for _, a := range s.cfg.AccountTags {
		d.Accounts = append(d.Accounts, navItem{Label: accountLabel(a), Query: tagQuery(a)})
	}
	for i := range d.Accounts {
		add(&d.Accounts[i])
	}
	d.Attachments = navItem{Label: "Attachments", Query: "tag:attachment"}
	add(&d.Attachments)

	shown := map[string]bool{"new": true, "attachment": true}
	for _, a := range s.cfg.AccountTags {
		shown[a] = true
	}
	for _, t := range tags {
		if !shown[t] {
			d.Tags = append(d.Tags, navItem{Label: t, Query: tagQuery(t)})
		}
	}
	for i := range d.Tags {
		add(&d.Tags[i])
	}

	groups := map[string]int{}
	for _, f := range listFolders(s.cfg.MailRoot) {
		acct, rel, _ := strings.Cut(f, "/")
		gi, ok := groups[acct]
		if !ok {
			gi = len(d.Folders)
			groups[acct] = gi
			d.Folders = append(d.Folders, navGroup{Title: acct})
		}
		label := rel
		if label == "" {
			label = acct
		}
		d.Folders[gi].Items = append(d.Folders[gi].Items, navItem{Label: label, Query: nm.QuoteTerm("folder", f)})
	}
	for gi := range d.Folders {
		for i := range d.Folders[gi].Items {
			add(&d.Folders[gi].Items[i])
		}
	}

	qs := make([]string, len(items))
	for i, it := range items {
		qs[i] = it.Query
	}
	counts, err := s.nm.CountBatch(ctx, qs)
	if err != nil {
		return nil, err
	}
	for i, it := range items {
		it.Count = counts[i]
	}
	return d, nil
}

// listFolders returns the Maildir folders under root (directories that have
// a cur/ subdirectory), relative and sorted. It never descends into cur, new,
// tmp or dot-directories (.notmuch), so it never lists message files.
func listFolders(root string) []string {
	var out []string
	var walk func(rel string, depth int)
	walk = func(rel string, depth int) {
		if depth > 8 {
			return
		}
		entries, err := os.ReadDir(filepath.Join(root, rel))
		if err != nil {
			return
		}
		isMaildir := false
		for _, e := range entries {
			if e.IsDir() && e.Name() == "cur" {
				isMaildir = true
			}
		}
		if isMaildir && rel != "" {
			out = append(out, filepath.ToSlash(rel))
		}
		for _, e := range entries {
			n := e.Name()
			if !e.IsDir() || strings.HasPrefix(n, ".") || n == "cur" || n == "new" || n == "tmp" {
				continue
			}
			walk(filepath.Join(rel, n), depth+1)
		}
	}
	walk("", 0)
	sort.Strings(out)
	return out
}
