package nm

import (
	"encoding/base64"
	"errors"
	"strconv"
	"strings"
	"unicode/utf8"
)

// MaxQueryLen bounds user queries passed to notmuch.
const MaxQueryLen = 1000

// maxMsgIDLen is the RFC 5322 line limit; real message ids are far shorter.
const maxMsgIDLen = 998

// ErrBadQuery is returned for queries that are too long or contain newlines.
var ErrBadQuery = errors.New("notmuch: invalid query")

// Args builds a notmuch argument list. The query always comes last, as one
// argument, after "--", so it can never be read as an option.
func Args(sub string, opts []string, query string) []string {
	args := make([]string, 0, len(opts)+3)
	args = append(args, sub)
	args = append(args, opts...)
	return append(args, "--", query)
}

// ValidThreadID reports whether s looks like a notmuch thread id (16 lowercase hex digits).
func ValidThreadID(s string) bool {
	if len(s) != 16 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

// ParsePart parses a MIME part number in 1..9999 (digits only).
func ParsePart(s string) (int, bool) {
	if len(s) == 0 || len(s) > 4 {
		return 0, false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 1 || n > 9999 {
		return 0, false
	}
	return n, true
}

// EncodeMsgID encodes a message id for use in a URL path segment.
func EncodeMsgID(id string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(id))
}

// DecodeMsgID reverses EncodeMsgID and validates the result: valid UTF-8,
// no control characters, 1..998 bytes.
func DecodeMsgID(s string) (string, bool) {
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil || len(b) == 0 || len(b) > maxMsgIDLen || !utf8.Valid(b) {
		return "", false
	}
	for _, r := range string(b) {
		if r < 0x20 || r == 0x7f {
			return "", false
		}
	}
	return string(b), true
}

// QuoteTerm returns prefix:"v" with embedded double quotes doubled, which is
// how the notmuch/Xapian query parser escapes them inside a phrase.
func QuoteTerm(prefix, v string) string {
	return prefix + `:"` + strings.ReplaceAll(v, `"`, `""`) + `"`
}

// NormalizeQuery trims q, maps an empty query to "*", and rejects queries that
// are too long or contain line breaks (which would split a --batch request).
func NormalizeQuery(q string) (string, error) {
	q = strings.TrimSpace(q)
	if len(q) > MaxQueryLen || strings.ContainsAny(q, "\r\n\x00") {
		return "", ErrBadQuery
	}
	if q == "" {
		return "*", nil
	}
	return q, nil
}
