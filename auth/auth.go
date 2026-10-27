// Package auth implements moderator session cookies and CSRF tokens. Both
// are HMAC-signed with the instance secret, so nothing needs to be stored.
package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"strconv"
	"strings"
	"time"
)

// CookieName is the moderator session cookie.
const CookieName = "bergamot_mod"

// SessionTTL is how long a login lasts.
const SessionTTL = 12 * time.Hour

func mac(secret string, parts ...string) string {
	h := hmac.New(sha256.New, []byte(secret))
	for _, p := range parts {
		h.Write([]byte(p))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

// Sign produces a session cookie value for a moderator.
func Sign(secret, name string, now time.Time) string {
	exp := strconv.FormatInt(now.Add(SessionTTL).Unix(), 10)
	return name + "|" + exp + "|" + mac(secret, "session", name, exp)
}

// Verify checks a cookie value and returns the moderator name.
func Verify(secret, cookie string, now time.Time) (string, bool) {
	if secret == "" || cookie == "" {
		return "", false
	}
	parts := strings.Split(cookie, "|")
	if len(parts) != 3 {
		return "", false
	}
	name, exp, sig := parts[0], parts[1], parts[2]
	expUnix, err := strconv.ParseInt(exp, 10, 64)
	if err != nil || now.Unix() > expUnix {
		return "", false
	}
	want := mac(secret, "session", name, exp)
	if subtle.ConstantTimeCompare([]byte(want), []byte(sig)) != 1 {
		return "", false
	}
	return name, true
}

// CSRF derives a form token from the session cookie.
func CSRF(secret, cookie string) string {
	return mac(secret, "csrf", cookie)
}

// CheckCSRF validates a submitted token.
func CheckCSRF(secret, cookie, token string) bool {
	if cookie == "" || token == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(CSRF(secret, cookie)), []byte(token)) == 1
}
