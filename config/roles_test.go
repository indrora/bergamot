package config

import (
	"strings"
	"testing"
)

func TestModeratorRoles(t *testing.T) {
	base := "secret: s\nboards:\n  - name: b\n  - name: k\nmoderators:\n"
	parse := func(mods string) (*Config, error) { return Parse([]byte(base + mods)) }

	// No role: admin, for configs from before roles existed.
	c, err := parse("  - {name: a, password_hash: x}\n")
	if err != nil {
		t.Fatal(err)
	}
	if m := c.Moderators[0]; m.Role != RoleAdmin || !m.IsAdmin() || !m.Moderates("k") {
		t.Errorf("legacy login = %+v", m)
	}

	c, err = parse("  - {name: m, password_hash: x, role: mod, boards: [b]}\n  - {name: s, password_hash: x, role: mod, boards: ['*']}\n")
	if err != nil {
		t.Fatal(err)
	}
	m, s := c.Moderators[0], c.Moderators[1]
	if m.IsAdmin() || !m.Moderates("b") || m.Moderates("k") || m.Moderates("") {
		t.Errorf("mod = %+v", m)
	}
	if s.IsAdmin() || !s.Moderates("b") || !s.Moderates("k") {
		t.Errorf("star mod = %+v", s)
	}

	bad := map[string]string{
		"unknown role":   "  - {name: a, password_hash: x, role: god}\n",
		"mod no boards":  "  - {name: a, password_hash: x, role: mod}\n",
		"mod bad board":  "  - {name: a, password_hash: x, role: mod, boards: [zz]}\n",
		"duplicate name": "  - {name: a, password_hash: x}\n  - {name: a, password_hash: y}\n",
	}
	for what, mods := range bad {
		if _, err := parse(mods); err == nil {
			t.Errorf("%s: accepted", what)
		} else if !strings.Contains(err.Error(), "moderator") {
			t.Errorf("%s: unexpected error %v", what, err)
		}
	}
}
