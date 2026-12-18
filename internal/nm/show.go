package nm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
)

// ErrNotFound means the thread or message does not exist (or the id is invalid).
var ErrNotFound = errors.New("notmuch: not found")

// Message is one message from `notmuch show --format=json`.
type Message struct {
	ID           string            `json:"id"`
	Match        bool              `json:"match"`
	Filename     []string          `json:"filename"`
	Timestamp    int64             `json:"timestamp"`
	DateRelative string            `json:"date_relative"`
	Tags         []string          `json:"tags"`
	Headers      map[string]string `json:"headers"`
	Body         []Part            `json:"body"`
}

// Part is one MIME part. Content is a string for text parts, an array of
// parts for multipart/*, an array of {headers, body} for message/rfc822, and
// absent for other parts (and for text/html unless --include-html).
type Part struct {
	ID          int             `json:"id"`
	ContentType string          `json:"content-type"`
	Content     json.RawMessage `json:"content"`
	Charset     string          `json:"content-charset"`
	Disposition string          `json:"content-disposition"`
	ContentID   string          `json:"content-id"`
	Filename    string          `json:"filename"`
	Encoding    string          `json:"content-transfer-encoding"`
	Length      int64           `json:"content-length"` // encoded size, as notmuch reports it
}

// Text returns the decoded (UTF-8) content of a text part.
func (p Part) Text() (string, bool) {
	if len(p.Content) == 0 || p.Content[0] != '"' {
		return "", false
	}
	var s string
	if err := json.Unmarshal(p.Content, &s); err != nil {
		return "", false
	}
	return s, true
}

// Children returns the sub-parts of a multipart part.
func (p Part) Children() []Part {
	if !strings.HasPrefix(strings.ToLower(p.ContentType), "multipart/") || len(p.Content) == 0 || p.Content[0] != '[' {
		return nil
	}
	var kids []Part
	if err := json.Unmarshal(p.Content, &kids); err != nil {
		return nil
	}
	return kids
}

// Embedded returns the message(s) inside a message/rfc822 part.
func (p Part) Embedded() []Message {
	if !strings.EqualFold(p.ContentType, "message/rfc822") || len(p.Content) == 0 || p.Content[0] != '[' {
		return nil
	}
	var ms []Message
	if err := json.Unmarshal(p.Content, &ms); err != nil {
		return nil
	}
	return ms
}

// ShowThread returns every message of a thread in date order (oldest first).
func (c *Client) ShowThread(ctx context.Context, tid string) ([]*Message, error) {
	if !ValidThreadID(tid) {
		return nil, ErrNotFound
	}
	out, err := c.R.Run(ctx, Args("show", []string{"--format=json", "--entire-thread=true", "--include-html=false"}, "thread:"+tid), nil)
	if err != nil {
		return nil, err
	}
	var threads []json.RawMessage
	if err := json.Unmarshal(out, &threads); err != nil {
		return nil, fmt.Errorf("notmuch show: bad JSON: %w", err)
	}
	var msgs []*Message
	for _, th := range threads {
		if err := flatten(th, &msgs); err != nil {
			return nil, err
		}
	}
	if len(msgs) == 0 {
		return nil, ErrNotFound
	}
	sort.SliceStable(msgs, func(i, j int) bool { return msgs[i].Timestamp < msgs[j].Timestamp })
	return msgs, nil
}

// flatten walks a notmuch thread tree: a list of [message, [replies...]] pairs.
func flatten(raw json.RawMessage, out *[]*Message) error {
	var pairs [][]json.RawMessage
	if err := json.Unmarshal(raw, &pairs); err != nil {
		return fmt.Errorf("notmuch show: bad thread JSON: %w", err)
	}
	for _, pair := range pairs {
		if len(pair) != 2 {
			return fmt.Errorf("notmuch show: bad thread node")
		}
		if string(pair[0]) != "null" {
			m := new(Message)
			if err := json.Unmarshal(pair[0], m); err != nil {
				return fmt.Errorf("notmuch show: bad message JSON: %w", err)
			}
			*out = append(*out, m)
		}
		if err := flatten(pair[1], out); err != nil {
			return err
		}
	}
	return nil
}

// ShowMessage returns one message by Message-ID, optionally with HTML parts' content.
func (c *Client) ShowMessage(ctx context.Context, msgID string, includeHTML bool) (*Message, error) {
	opts := []string{"--format=json", "--entire-thread=false", "--include-html=" + strconv.FormatBool(includeHTML)}
	out, err := c.R.Run(ctx, Args("show", opts, QuoteTerm("id", msgID)), nil)
	if err != nil {
		return nil, err
	}
	var threads []json.RawMessage
	if err := json.Unmarshal(out, &threads); err != nil {
		return nil, fmt.Errorf("notmuch show: bad JSON: %w", err)
	}
	var msgs []*Message
	for _, th := range threads {
		if err := flatten(th, &msgs); err != nil {
			return nil, err
		}
	}
	for _, m := range msgs {
		if m.ID == msgID {
			return m, nil
		}
	}
	return nil, ErrNotFound
}

// StreamPart writes the decoded bytes of one MIME part to w.
func (c *Client) StreamPart(ctx context.Context, msgID string, part int, w io.Writer) error {
	return c.R.Stream(ctx, Args("show", []string{"--format=raw", "--part=" + strconv.Itoa(part)}, QuoteTerm("id", msgID)), w)
}

// StreamRaw writes the whole message file (RFC 822) to w.
func (c *Client) StreamRaw(ctx context.Context, msgID string, w io.Writer) error {
	return c.R.Stream(ctx, Args("show", []string{"--format=raw"}, QuoteTerm("id", msgID)), w)
}
