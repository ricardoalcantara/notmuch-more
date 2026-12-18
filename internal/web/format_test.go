package web

import (
	"net/http/httptest"
	"testing"

	"github.com/ricardoalcantara/notmuch-more/internal/nm"
)

// A cursor at timestamp 0 (mail with no usable date) is still a cursor.
func TestCursorZeroRoundTrip(t *testing.T) {
	u := listURL("x", nm.Cursor{Set: true, Before: 0, Seen: []string{"00000000000000aa"}}, "")
	if u != "/?q=x&before=0&seen=00000000000000aa" {
		t.Fatalf("url = %s", u)
	}
	r := httptest.NewRequest("GET", u, nil)
	if cur := parseCursor(r); !cur.Set || cur.Before != 0 || len(cur.Seen) != 1 {
		t.Errorf("parsed = %+v", cur)
	}
	if cur := parseCursor(httptest.NewRequest("GET", "/?q=x", nil)); cur.Set {
		t.Errorf("no before param parsed as cursor: %+v", cur)
	}
}
