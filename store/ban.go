package store

import (
	"errors"
	"fmt"
	"net"
	"strings"
	"time"

	badger "github.com/dgraph-io/badger/v4"
)

// NormalizeBanTarget canonicalises a ban target: a single IP or a CIDR
// range. Single IPs come back as the IP string; ranges as network/bits
// with host bits cleared, so "10.1.2.3/8" becomes "10.0.0.0/8".
func NormalizeBanTarget(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", errors.New("empty ban target")
	}
	if strings.Contains(s, "/") {
		_, n, err := net.ParseCIDR(s)
		if err != nil {
			return "", fmt.Errorf("bad CIDR %q", s)
		}
		return n.String(), nil
	}
	ip := net.ParseIP(s)
	if ip == nil {
		return "", fmt.Errorf("bad IP %q", s)
	}
	return ip.String(), nil
}

// banMatches reports whether the ban's target covers ip.
func banMatches(target string, ip net.IP) bool {
	if ip == nil {
		return false
	}
	if strings.Contains(target, "/") {
		_, n, err := net.ParseCIDR(target)
		return err == nil && n.Contains(ip)
	}
	t := net.ParseIP(target)
	return t != nil && t.Equal(ip)
}

// FindBan returns the ban covering ip: an exact entry if there is one,
// otherwise the first CIDR entry that contains it. Expired bans are
// skipped. Returns ErrNotFound when nothing applies.
func (s *Store) FindBan(ipStr string, now time.Time) (*Ban, error) {
	ip := net.ParseIP(strings.TrimSpace(ipStr))
	if ip == nil {
		return nil, ErrNotFound
	}
	var found *Ban
	err := s.db.View(func(txn *badger.Txn) error {
		// Fast path: exact match.
		b := &Ban{}
		if err := getJSON(txn, keyBan(ip.String()), b); err == nil && b.Active(now) {
			found = b
			return nil
		}
		// Slow path: scan ranges. The ban list is small in practice.
		it := txn.NewIterator(badger.DefaultIteratorOptions)
		defer it.Close()
		for it.Seek(prefixBan); it.ValidForPrefix(prefixBan); it.Next() {
			target := strings.TrimPrefix(string(it.Item().Key()), "ban:")
			if !strings.Contains(target, "/") || !banMatches(target, ip) {
				continue
			}
			cand := &Ban{}
			if err := it.Item().Value(func(v []byte) error { return unmarshal(v, cand) }); err != nil {
				return err
			}
			if cand.Active(now) {
				found = cand
				return nil
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if found == nil {
		return nil, ErrNotFound
	}
	return found, nil
}
