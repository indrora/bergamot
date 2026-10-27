package config

import (
	"testing"
	"time"
)

func TestBoardDefaultsAndOverrides(t *testing.T) {
	src := `
secret: s
board_defaults:
  threads_per_page: 15
  bump_limit: 500
  max_age: 72h
  css: site.css
boards:
  - name: a
  - name: b
    title: Bee
    max_age: 0s
    threads_per_page: 5
    css: ""
  - name: c
    max_age: 1h
`
	c, err := Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	a, _ := c.Board("a")
	b, _ := c.Board("b")
	cc, _ := c.Board("c")

	if a.ThreadsPerPage != 15 || a.BumpLimit != 500 || a.MaxAge != 72*time.Hour || a.CSS != "site.css" {
		t.Errorf("a did not inherit defaults: %+v", a.BoardSettings)
	}
	if a.Title != "a" {
		t.Errorf("a title should default to name, got %q", a.Title)
	}
	// Built-in fallbacks fill what board_defaults left out.
	if a.Pages != 10 || a.Grace != 24*time.Hour {
		t.Errorf("a missing built-in fallbacks: %+v", a.BoardSettings)
	}
	if b.ThreadsPerPage != 5 || b.Title != "Bee" {
		t.Errorf("b override failed: %+v", b)
	}
	if b.MaxAge != 0 {
		t.Errorf("b: explicit max_age: 0s should override the 72h default, got %v", b.MaxAge)
	}
	if b.CSS != "" {
		t.Errorf("b: explicit empty css should override, got %q", b.CSS)
	}
	if b.BumpLimit != 500 {
		t.Errorf("b should still inherit bump_limit, got %d", b.BumpLimit)
	}
	if cc.MaxAge != time.Hour {
		t.Errorf("c max_age: got %v", cc.MaxAge)
	}
	if a.CSSHref() != "/static/site.css" {
		t.Errorf("CSSHref: %q", a.CSSHref())
	}
}

func TestNoBoardDefaultsBlock(t *testing.T) {
	c, err := Parse([]byte("secret: s\nboards:\n  - name: x\n"))
	if err != nil {
		t.Fatal(err)
	}
	x, _ := c.Board("x")
	if x.ThreadsPerPage != 10 || x.BumpLimit != 300 || x.Grace != 24*time.Hour {
		t.Errorf("built-in defaults not applied: %+v", x.BoardSettings)
	}
}

func TestDefaultTemplateParses(t *testing.T) {
	dir := t.TempDir()
	if err := WriteDefault(dir+"/config.yaml", "sekrit"); err != nil {
		t.Fatal(err)
	}
	m, err := Open(dir + "/config.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if m.Get().Secret != "sekrit" || len(m.Get().Boards) != 1 {
		t.Errorf("unexpected default config: %+v", m.Get())
	}
}

func TestRejects(t *testing.T) {
	bad := []string{
		"boards: []\n",                                   // no secret
		"secret: s\nboards:\n  - name: 'B!'\n",           // bad name
		"secret: s\nboards:\n  - name: a\n  - name: a\n", // dup
		"secret: s\nboards:\n  - name: a\n    css: ../x.css\n",
	}
	for _, src := range bad {
		if _, err := Parse([]byte(src)); err == nil {
			t.Errorf("expected error for %q", src)
		}
	}
}
