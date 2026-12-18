package nm

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// Client runs read-only notmuch queries.
type Client struct {
	R Runner
}

// NewClient wraps a Runner.
func NewClient(r Runner) *Client { return &Client{R: r} }

// Thread is one row of `notmuch search --format=json`.
type Thread struct {
	ID           string   `json:"thread"`
	Timestamp    int64    `json:"timestamp"`
	DateRelative string   `json:"date_relative"`
	Matched      int      `json:"matched"`
	Total        int      `json:"total"`
	Authors      string   `json:"authors"`
	Subject      string   `json:"subject"`
	Tags         []string `json:"tags"`
}

// Cursor marks where the next page starts: threads whose newest matching
// message is at or before Before, excluding the ids in Seen (already shown
// threads that sit exactly at Before). The zero value is the first page.
type Cursor struct {
	Set    bool // false: first page
	Before int64
	Seen   []string
}

// MaxSeen bounds the Seen list carried in URLs.
const MaxSeen = 200

// Page is one page of search results.
type Page struct {
	Threads []Thread
	Next    *Cursor // nil on the last page
}

const maxRounds = 3

// Search returns up to pageSize threads, newest first, using keyset
// pagination: page N+1 queries "( q ) and date:..@Before" and drops threads
// already shown (those in Seen, and those that also match after Before, which
// sorted higher and so appeared on an earlier page). Every page costs about
// the same, unlike --offset, which builds every skipped thread.
func (c *Client) Search(ctx context.Context, q string, cur Cursor, pageSize int) (Page, error) {
	q0, err := NormalizeQuery(q)
	if err != nil {
		return Page{}, err
	}
	if pageSize < 1 {
		pageSize = 50
	}
	eff := q0
	if cur.Set {
		// Mail with no usable Date has timestamp 0, which "date:..@B" never
		// matches; it sorts last, so it belongs on the final pages.
		eff = and(q0, "( date:..@"+strconv.FormatInt(cur.Before, 10)+" or date:@0..@0 )")
	}
	seen := make(map[string]bool, len(cur.Seen))
	for _, id := range cur.Seen {
		seen[id] = true
	}

	fetch := pageSize + 1 + len(cur.Seen)
	if cur.Set {
		// Threads that also match above the boundary get dropped; fetch some
		// slack so one round is normally enough.
		fetch += pageSize / 2
	}
	var res, kept []Thread
	for round := 0; ; round++ {
		res, err = c.search(ctx, eff, fetch)
		if err != nil {
			return Page{}, err
		}
		kept, err = c.dropShown(ctx, q0, cur, res, seen)
		if err != nil {
			return Page{}, err
		}
		if len(kept) > pageSize || len(res) < fetch || round == maxRounds-1 {
			break
		}
		fetch *= 2
	}

	page := Page{Threads: kept}
	switch {
	case len(kept) > pageSize:
		page.Threads = kept[:pageSize]
		page.Next = nextCursor(page.Threads, cur)
	case len(res) == fetch && len(res) > 0:
		// Rounds exhausted with more results waiting (many dropped rows):
		// continue after the last examined thread.
		page.Next = nextCursor(res, cur)
	}
	return page, nil
}

// nextCursor continues after the last of rows: Before is its timestamp and
// Seen lists every row at that same second (plus the previous Seen when the
// second did not change), so ties are never shown twice or skipped.
func nextCursor(rows []Thread, cur Cursor) *Cursor {
	last := rows[len(rows)-1].Timestamp
	next := &Cursor{Set: true, Before: last}
	if cur.Set && last == cur.Before {
		next.Seen = append(next.Seen, cur.Seen...)
	}
	for _, t := range rows {
		if t.Timestamp == last {
			next.Seen = append(next.Seen, t.ID)
		}
	}
	if len(next.Seen) > MaxSeen {
		next.Seen = next.Seen[len(next.Seen)-MaxSeen:]
	}
	return next
}

func (c *Client) search(ctx context.Context, q string, limit int) ([]Thread, error) {
	out, err := c.R.Run(ctx, Args("search", []string{"--format=json", "--sort=newest-first", "--limit=" + strconv.Itoa(limit)}, q), nil)
	if err != nil {
		return nil, err
	}
	var ts []Thread
	if err := json.Unmarshal(out, &ts); err != nil {
		return nil, fmt.Errorf("notmuch search: bad JSON: %w", err)
	}
	return ts, nil
}

// dropShown removes threads that an earlier page already showed.
func (c *Client) dropShown(ctx context.Context, q0 string, cur Cursor, res []Thread, seen map[string]bool) ([]Thread, error) {
	var cand []Thread
	for _, t := range res {
		if !seen[t.ID] && ValidThreadID(t.ID) {
			cand = append(cand, t)
		}
	}
	if !cur.Set || len(cand) == 0 {
		return cand, nil
	}
	after := and(q0, "date:@"+strconv.FormatInt(cur.Before+1, 10)+"..")
	qs := make([]string, len(cand))
	for i, t := range cand {
		qs[i] = "thread:" + t.ID + " and " + after
	}
	counts, err := c.CountBatch(ctx, qs)
	if err != nil {
		return nil, err
	}
	kept := cand[:0]
	for i, t := range cand {
		if counts[i] == 0 {
			kept = append(kept, t)
		}
	}
	return kept, nil
}

// and combines a user query with an extra term. notmuch treats "*" as
// match-all only when it is the entire query ("( * )" matches nothing), so
// "*" is dropped rather than wrapped.
func and(q0, term string) string {
	if q0 == "*" {
		return term
	}
	return "( " + q0 + " ) and " + term
}

// Count returns the number of messages matching q.
func (c *Client) Count(ctx context.Context, q string) (int, error) {
	q0, err := NormalizeQuery(q)
	if err != nil {
		return 0, err
	}
	out, err := c.R.Run(ctx, Args("count", nil, q0), nil)
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(strings.TrimSpace(string(out)))
}

// CountBatch counts messages for each query with one `notmuch count --batch`.
func (c *Client) CountBatch(ctx context.Context, queries []string) ([]int, error) {
	if len(queries) == 0 {
		return nil, nil
	}
	var in bytes.Buffer
	for _, q := range queries {
		if strings.ContainsAny(q, "\r\n\x00") || len(q) > 4*MaxQueryLen {
			return nil, ErrBadQuery
		}
		in.WriteString(q)
		in.WriteByte('\n')
	}
	out, err := c.R.Run(ctx, []string{"count", "--batch"}, &in)
	if err != nil {
		return nil, err
	}
	counts := make([]int, 0, len(queries))
	sc := bufio.NewScanner(bytes.NewReader(out))
	for sc.Scan() {
		n, err := strconv.Atoi(strings.TrimSpace(sc.Text()))
		if err != nil {
			return nil, fmt.Errorf("notmuch count --batch: bad output %q", sc.Text())
		}
		counts = append(counts, n)
	}
	if len(counts) != len(queries) {
		return nil, fmt.Errorf("notmuch count --batch: %d results for %d queries", len(counts), len(queries))
	}
	return counts, nil
}

// Tags lists every tag in the index.
func (c *Client) Tags(ctx context.Context) ([]string, error) {
	out, err := c.R.Run(ctx, Args("search", []string{"--output=tags"}, "*"), nil)
	if err != nil {
		return nil, err
	}
	var tags []string
	for _, l := range strings.Split(string(out), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			tags = append(tags, l)
		}
	}
	return tags, nil
}
