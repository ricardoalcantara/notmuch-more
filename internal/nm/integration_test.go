//go:build integration

package nm

import (
	"context"
	"os"
	"testing"
)

// Run against a real notmuch and an indexed fixture Maildir:
//
//	NOTMUCH_BIN=/path/to/notmuch-wrapper go test -tags integration ./internal/nm/
func integrationClient(t *testing.T) *Client {
	bin := os.Getenv("NOTMUCH_BIN")
	if bin == "" {
		t.Skip("NOTMUCH_BIN not set")
	}
	return NewClient(NewCLI(bin, 4))
}

func TestIntegrationWalkAllPages(t *testing.T) {
	c := integrationClient(t)
	want, err := c.R.Run(context.Background(), []string{"count", "--output=threads", "--", "*"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, size := range []int{50, 7} {
		ids := map[string]bool{}
		var last int64 = 1 << 62
		cur := Cursor{}
		for pages := 0; pages < 1000; pages++ {
			p, err := c.Search(context.Background(), "*", cur, size)
			if err != nil {
				t.Fatal(err)
			}
			for _, th := range p.Threads {
				if ids[th.ID] {
					t.Fatalf("size %d: duplicate thread %s (%s)", size, th.ID, th.Subject)
				}
				if th.Timestamp > last {
					t.Fatalf("size %d: order broken at %s", size, th.ID)
				}
				ids[th.ID], last = true, th.Timestamp
			}
			if p.Next == nil {
				break
			}
			cur = *p.Next
		}
		if got := len(ids); string(want) != itoa(got)+"\n" {
			t.Fatalf("size %d: walked %d threads, index has %s", size, got, want)
		}
	}
}

func itoa(n int) string {
	b := []byte{}
	if n == 0 {
		return "0"
	}
	for ; n > 0; n /= 10 {
		b = append([]byte{byte('0' + n%10)}, b...)
	}
	return string(b)
}

func TestIntegrationHostileQueries(t *testing.T) {
	c := integrationClient(t)
	for _, q := range []string{"-foo", "--format=raw", `"Ação"`, "subject:relatório", `from:"José Ação"`, "subject:("} {
		if _, err := c.Search(context.Background(), q, Cursor{}, 50); err != nil {
			t.Errorf("query %q: %v", q, err)
		}
	}
	n, err := c.Count(context.Background(), "subject:relatório")
	if err != nil || n < 1 {
		t.Errorf("unicode count = %d, %v", n, err)
	}
}
