package ui

import (
	"crypto/sha256"
	"encoding/base64"
	"strings"
)

// tripLen is the number of characters in a displayed tripcode.
const tripLen = 10

// ParseName splits a submitted name field into a display name and tripcode.
//
//	"Anon"           -> "Anon", ""
//	"Anon#key"       -> "Anon", "!xxxxxxxxxx"      (public trip)
//	"Anon##key"      -> "Anon", "!!xxxxxxxxxx"     (secure trip, salted)
//
// Trips are SHA-256 based and deliberately not DES-crypt compatible.
func ParseName(field, secret string) (name, trip string) {
	field = strings.TrimSpace(field)
	if i := strings.Index(field, "##"); i >= 0 {
		key := field[i+2:]
		name = strings.TrimSpace(field[:i])
		if key != "" {
			trip = "!!" + hashTrip("secure:"+secret+":"+key)
		}
		return
	}
	if i := strings.Index(field, "#"); i >= 0 {
		key := field[i+1:]
		name = strings.TrimSpace(field[:i])
		if key != "" {
			trip = "!" + hashTrip("trip:"+key)
		}
		return
	}
	return field, ""
}

func hashTrip(s string) string {
	sum := sha256.Sum256([]byte(s))
	enc := base64.RawStdEncoding.EncodeToString(sum[:])
	// Avoid '+' and '/' so trips are safe in URLs and easy to read.
	enc = strings.NewReplacer("+", ".", "/", "_").Replace(enc)
	if len(enc) > tripLen {
		enc = enc[:tripLen]
	}
	return enc
}
