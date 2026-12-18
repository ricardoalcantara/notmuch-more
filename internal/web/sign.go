package web

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"net/url"
	"strconv"
	"time"
)

// signedTTL is how long iframe and cid URLs stay valid.
const signedTTL = 12 * time.Hour

// Signer makes and checks HMAC-signed URLs for resources the sandboxed
// iframe loads. The iframe has an opaque origin, so its requests may not
// carry basic-auth credentials; a signature limits such a URL to one path
// (one message part) and an expiry. The key is random per process.
type Signer struct{ key []byte }

// NewSigner returns a signer with a fresh random key.
func NewSigner() *Signer {
	k := make([]byte, 32)
	if _, err := rand.Read(k); err != nil {
		panic(err)
	}
	return &Signer{key: k}
}

// Sign returns the signature of path valid until exp (Unix seconds).
func (s *Signer) Sign(path string, exp int64) string {
	m := hmac.New(sha256.New, s.key)
	m.Write([]byte(path))
	m.Write([]byte{'\n'})
	m.Write([]byte(strconv.FormatInt(exp, 10)))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

// Verify checks sig for path and exp at time now.
func (s *Signer) Verify(path, sig string, exp int64, now time.Time) bool {
	if exp < now.Unix() {
		return false
	}
	want := s.Sign(path, exp)
	return hmac.Equal([]byte(sig), []byte(want))
}

// URL returns path with exp and sig query parameters.
func (s *Signer) URL(path string, now time.Time) string {
	exp := now.Add(signedTTL).Unix()
	v := url.Values{"exp": {strconv.FormatInt(exp, 10)}, "sig": {s.Sign(path, exp)}}
	return path + "?" + v.Encode()
}
