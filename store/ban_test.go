package store

import (
	"testing"
	"time"
)

func TestNormalizeBanTarget(t *testing.T) {
	cases := map[string]string{
		"10.1.2.3":        "10.1.2.3",
		" 10.1.2.3/8 ":    "10.0.0.0/8",
		"192.168.1.77/24": "192.168.1.0/24",
		"2001:db8::1":     "2001:db8::1",
		"2001:db8::1/32":  "2001:db8::/32",
	}
	for in, want := range cases {
		got, err := NormalizeBanTarget(in)
		if err != nil || got != want {
			t.Errorf("%q: got %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "nope", "10.0.0.0/33", "1.2.3"} {
		if _, err := NormalizeBanTarget(bad); err == nil {
			t.Errorf("%q: expected error", bad)
		}
	}
}

func TestFindBanCIDR(t *testing.T) {
	st, err := Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	now := time.Now()
	must := func(b *Ban) {
		t.Helper()
		if err := st.PutBan(b); err != nil {
			t.Fatal(err)
		}
	}
	must(&Ban{IP: "10.0.0.0/8", Reason: "range", Created: now})
	must(&Ban{IP: "10.5.5.5", Reason: "exact", Created: now})
	must(&Ban{IP: "172.16.0.0/12", Reason: "expired", Created: now, Expires: now.Add(-time.Hour)})

	if b, err := st.FindBan("10.5.5.5", now); err != nil || b.Reason != "exact" {
		t.Errorf("exact should win: %v %v", b, err)
	}
	if b, err := st.FindBan("10.200.1.1", now); err != nil || b.Reason != "range" {
		t.Errorf("range should match: %v %v", b, err)
	}
	if _, err := st.FindBan("172.16.9.9", now); err != ErrNotFound {
		t.Errorf("expired range should not match, got %v", err)
	}
	if _, err := st.FindBan("8.8.8.8", now); err != ErrNotFound {
		t.Errorf("unrelated ip matched: %v", err)
	}
	if _, err := st.FindBan("garbage", now); err != ErrNotFound {
		t.Errorf("garbage ip: %v", err)
	}
	if err := st.PutBan(&Ban{IP: "not an ip"}); err == nil {
		t.Error("PutBan should reject a bad target")
	}
}
