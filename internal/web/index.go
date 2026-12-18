package web

import (
	"context"
	"errors"
	"html/template"
	"log"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ricardoalcantara/notmuch-more/internal/mail"
	"github.com/ricardoalcantara/notmuch-more/internal/nm"
)

const pageSize = 50

type pageData struct {
	Title      string
	Light      bool
	CSS, JS    string
	Favicon    string
	Query      string
	Chips      []chip
	Count      int
	HasCount   bool
	Sidebar    *sidebarData
	Rows       []rowView
	OlderHref  string
	NewestHref string
	Thread     *threadView
	BackHref   string
	Error      string
	Status     int
	Sync       syncView
}

type rowView struct {
	Href         string
	Date         string
	DateFull     string
	Subject      string
	Authors      []link
	Count        string
	Attachment   bool
	Account      string
	AccountClass string
	Tags         []string
	Selected     bool
}

type threadView struct {
	Subject  string
	Tags     []string
	Messages []msgView
}

type hdrView struct {
	Name  string
	Links []link
	Text  string
}

type bodyView struct {
	FrameName      string
	FrameURL       string
	FrameImagesURL string
	Text           template.HTML
	NoBody         bool
}

// attView is one attachment: Href downloads it; ViewHref, when set, opens
// it in a new tab.
type attView struct{ Name, Type, Size, Href, ViewHref string }

type embView struct {
	Headers     []hdrView
	Body        bodyView
	Attachments []attView
}

type msgView struct {
	ID          string
	Open        bool
	Match       bool
	FromName    string
	Date        string
	DateFull    string
	Snippet     string
	Headers     []hdrView
	Body        bodyView
	ToggleHref  string
	ToggleLabel string
	Attachments []attView
	RawHref     string
	Embedded    []embView
}

func parseCursor(r *http.Request) nm.Cursor {
	var cur nm.Cursor
	b, err := strconv.ParseInt(r.URL.Query().Get("before"), 10, 64)
	if err != nil || b < 0 {
		return cur
	}
	cur.Set, cur.Before = true, b
	for _, id := range strings.Split(r.URL.Query().Get("seen"), ",") {
		if nm.ValidThreadID(id) && len(cur.Seen) < nm.MaxSeen {
			cur.Seen = append(cur.Seen, id)
		}
	}
	return cur
}

func (s *Server) basePage(r *http.Request) *pageData {
	light := false
	if c, err := r.Cookie("theme"); err == nil && c.Value == "light" {
		light = true
	}
	sv := s.syncInfo()
	q := r.URL.Query()
	q.Del("partial")
	sv.Back = (&url.URL{Path: r.URL.Path, RawQuery: q.Encode()}).String()
	return &pageData{Light: light, CSS: s.static.url("app.css"), JS: s.static.url("app.js"), Favicon: s.static.url("favicon.svg"), Status: http.StatusOK, Sync: sv}
}

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	qv := r.URL.Query()
	p := s.basePage(r)
	p.Query = qv.Get("q")
	p.Chips = dateChips(p.Query)
	cur := parseCursor(r)
	tid := qv.Get("t")
	partial := qv.Get("partial") == "1"
	textView := qv.Get("text") == "1"

	if tid != "" && !nm.ValidThreadID(tid) {
		s.renderError(w, r, p, http.StatusNotFound, "That thread does not exist.")
		return
	}
	if _, err := nm.NormalizeQuery(p.Query); err != nil {
		s.renderError(w, r, p, http.StatusBadRequest, "The query is too long or has line breaks (max "+strconv.Itoa(nm.MaxQueryLen)+" characters).")
		return
	}

	var (
		wg                  sync.WaitGroup
		page                nm.Page
		msgs                []*nm.Message
		searchErr, countErr error
		sideErr, threadErr  error
	)
	run := func(f func()) { wg.Add(1); go func() { defer wg.Done(); f() }() }
	run(func() { page, searchErr = s.nm.Search(ctx, p.Query, cur, pageSize) })
	if !partial {
		run(func() { p.Count, countErr = s.nm.Count(ctx, p.Query); p.HasCount = countErr == nil })
		run(func() { p.Sidebar, sideErr = s.sidebar(ctx, strings.TrimSpace(p.Query)) })
		if tid != "" {
			run(func() { msgs, threadErr = s.nm.ShowThread(ctx, tid) })
		}
	}
	wg.Wait()

	for _, err := range []error{searchErr, threadErr, countErr, sideErr} {
		if err == nil {
			continue
		}
		if errors.Is(err, nm.ErrNotFound) {
			s.renderError(w, r, p, http.StatusNotFound, "That thread does not exist.")
		} else {
			s.renderFailure(w, r, p, err)
		}
		return
	}

	now := s.now().In(time.Local)
	for _, t := range page.Threads {
		p.Rows = append(p.Rows, s.rowFor(t, p.Query, cur, tid, now))
	}
	if page.Next != nil {
		p.OlderHref = listURL(p.Query, *page.Next, "")
	}
	if cur.Set {
		p.NewestHref = listURL(p.Query, nm.Cursor{}, "")
	}
	if partial {
		s.render(w, http.StatusOK, "partial", p)
		return
	}
	p.Title = "notmuch-more"
	if p.Query != "" {
		p.Title = p.Query + " · notmuch-more"
	}
	if msgs != nil {
		p.Thread = s.threadFor(r, msgs, p.Query, cur, tid, textView)
		p.Title = p.Thread.Subject + " · notmuch-more"
		p.BackHref = listURL(p.Query, cur, "")
	}
	s.render(w, http.StatusOK, "layout", p)
}

func (s *Server) rowFor(t nm.Thread, q string, cur nm.Cursor, selected string, now time.Time) rowView {
	row := rowView{
		Href:     listURL(q, cur, t.ID),
		Date:     shortDate(t.Timestamp, now),
		DateFull: fullDate(t.Timestamp, now.Location()),
		Subject:  strings.TrimSpace(t.Subject),
		Authors:  authorLinks(t.Authors),
		Selected: t.ID == selected,
	}
	if row.Subject == "" {
		row.Subject = "(no subject)"
	}
	switch {
	case t.Matched < t.Total:
		row.Count = strconv.Itoa(t.Matched) + "/" + strconv.Itoa(t.Total)
	case t.Total > 1:
		row.Count = strconv.Itoa(t.Total)
	}
	for _, tag := range t.Tags {
		switch tag {
		case "attachment":
			row.Attachment = true
		case "new":
		default:
			if i := slices.Index(s.cfg.AccountTags, tag); i >= 0 && row.Account == "" {
				row.Account, row.AccountClass = tag, "acct-"+strconv.Itoa(i%6)
			} else {
				row.Tags = append(row.Tags, tag)
			}
		}
	}
	return row
}

func (s *Server) threadFor(r *http.Request, msgs []*nm.Message, q string, cur nm.Cursor, tid string, textView bool) *threadView {
	tv := &threadView{Subject: strings.TrimSpace(msgs[0].Headers["Subject"])}
	if tv.Subject == "" {
		tv.Subject = "(no subject)"
	}
	tags := map[string]bool{}
	loc := time.Local
	for i, m := range msgs {
		for _, t := range m.Tags {
			if !tags[t] && t != "new" {
				tags[t] = true
				tv.Tags = append(tv.Tags, t)
			}
		}
		v := mail.Analyze(m.Body)
		enc := nm.EncodeMsgID(m.ID)
		mv := msgView{
			ID:       "m" + strconv.Itoa(i),
			Open:     i == len(msgs)-1,
			Match:    m.Match,
			FromName: displayName(m.Headers["From"]),
			Date:     shortDate(m.Timestamp, s.now().In(loc)),
			DateFull: fullDate(m.Timestamp, loc),
			Snippet:  snippet(v.Text, 140),
			Headers:  headerViews(m.Headers),
			RawHref:  "/raw/" + enc,
		}
		mv.Headers = append(mv.Headers, hdrView{Name: "Date", Text: mv.DateFull})
		mv.Body = s.bodyFor(enc, v, "f-"+strconv.Itoa(i), textView)
		if v.HTMLPart != 0 && v.TextPart != 0 {
			base := listURL(q, cur, tid)
			if textView {
				mv.ToggleHref, mv.ToggleLabel = base+"#"+mv.ID, "HTML"
			} else {
				mv.ToggleHref, mv.ToggleLabel = base+"&text=1#"+mv.ID, "Plain text"
			}
		}
		mv.Attachments = attViews(enc, v.Attachments)
		// Forwarded messages, nested ones included, in order. Part ids are
		// global to the outer message, so links use its id.
		var addEmbedded func(es []mail.EmbeddedView)
		addEmbedded = func(es []mail.EmbeddedView) {
			for _, e := range es {
				mv.Embedded = append(mv.Embedded, embView{
					Headers:     append(headerViews(e.Headers), hdrView{Name: "Date", Text: e.Headers["Date"]}),
					Body:        s.bodyFor(enc, e.View, "f-"+strconv.Itoa(i)+"-"+strconv.Itoa(len(mv.Embedded)), textView),
					Attachments: attViews(enc, e.View.Attachments),
				})
				addEmbedded(e.View.Embedded)
			}
		}
		addEmbedded(v.Embedded)
		tv.Messages = append(tv.Messages, mv)
	}
	return tv
}

func attViews(enc string, atts []mail.Attachment) []attView {
	var out []attView
	for _, a := range atts {
		av := attView{
			Name: mail.SanitizeFilename(a.Name, "part-"+strconv.Itoa(a.Part)),
			Type: a.Type, Size: mail.HumanSize(a.Size),
			Href: "/part/" + enc + "/" + strconv.Itoa(a.Part),
		}
		if viewable(partType(a.Type, a.Name)) {
			av.ViewHref = "/view/" + enc + "/" + strconv.Itoa(a.Part)
		}
		out = append(out, av)
	}
	return out
}

func headerViews(h map[string]string) []hdrView {
	var out []hdrView
	for _, name := range []string{"From", "To", "Cc"} {
		if v := h[name]; v != "" {
			links, text := addressLinks(v)
			out = append(out, hdrView{Name: name, Links: links, Text: text})
		}
	}
	if v := strings.TrimSpace(h["Subject"]); v != "" {
		out = append(out, hdrView{Name: "Subject", Text: v})
	}
	return out
}

func (s *Server) bodyFor(enc string, v mail.View, frame string, textView bool) bodyView {
	b := bodyView{FrameName: frame}
	switch {
	case v.HTMLPart != 0 && !(textView && v.TextPart != 0):
		path := "/f/html/" + enc + "/" + strconv.Itoa(v.HTMLPart)
		b.FrameURL = s.signer.URL(path, s.now())
		b.FrameImagesURL = b.FrameURL + "&images=1"
	case v.TextPart != 0 || v.Text != "":
		b.Text = mail.RenderText(v.Text)
	default:
		b.NoBody = true
	}
	return b
}

const busyMessage = "The index is being updated, try again in a moment."

// renderFailure maps notmuch errors to a friendly page; details go to the log only.
func (s *Server) renderFailure(w http.ResponseWriter, r *http.Request, p *pageData, err error) {
	switch {
	case errors.Is(err, nm.ErrBusy):
		w.Header().Set("Retry-After", "5")
		s.renderError(w, r, p, http.StatusServiceUnavailable, busyMessage)
	case errors.Is(err, nm.ErrBadQuery):
		s.renderError(w, r, p, http.StatusBadRequest, "The query could not be parsed. Check quotes, parentheses, AND/OR/NOT and date: ranges.")
	case errors.Is(err, context.Canceled):
		// client went away
	case errors.Is(err, context.DeadlineExceeded):
		log.Printf("notmuch timeout: %v", err)
		s.renderError(w, r, p, http.StatusGatewayTimeout, "The search took too long. Try a narrower query.")
	default:
		log.Printf("notmuch error: %v", err)
		s.renderError(w, r, p, http.StatusInternalServerError, "Something went wrong reading the index.")
	}
}

func (s *Server) renderError(w http.ResponseWriter, r *http.Request, p *pageData, status int, msg string) {
	if p == nil {
		p = s.basePage(r)
	}
	p.Error, p.Status = msg, status
	p.Rows, p.Thread, p.OlderHref, p.NewestHref = nil, nil, "", ""
	if p.Title == "" {
		p.Title = "notmuch-more"
	}
	if r.URL.Query().Get("partial") == "1" {
		http.Error(w, msg, status)
		return
	}
	s.render(w, status, "layout", p)
}
