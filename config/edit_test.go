package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const editFixture = `# top comment stays
site_name: t
secret: s

# boards comment stays
boards:
  - name: b
    title: Random
    bump_limit: 100   # entry comment is lost on edit
  - name: k
    title: Keep

# mods comment stays
moderators: []
#  - name: example

uploads:
  max_size: 1
`

func openFixture(t *testing.T) *Manager {
	t.Helper()
	p := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(p, []byte(editFixture), 0o600); err != nil {
		t.Fatal(err)
	}
	m, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestPutModerator(t *testing.T) {
	m := openFixture(t)
	err := m.PutModerator(ModeratorEdit{Name: "alice", PasswordHash: "h", Role: RoleAdmin, Capcode: "Admin"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	err = m.PutModerator(ModeratorEdit{Name: "bob", PasswordHash: "h2", Role: RoleMod, Boards: []string{"b"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	cfg := m.Get()
	if len(cfg.Moderators) != 2 || cfg.Moderators[1].Boards[0] != "b" {
		t.Fatalf("mods = %+v", cfg.Moderators)
	}
	// Edit keeps the hash when none is given and drops boards for admins.
	err = m.PutModerator(ModeratorEdit{Name: "bob", Role: RoleAdmin}, nil)
	if err != nil {
		t.Fatal(err)
	}
	bob, _ := m.Get().Moderator("bob")
	if bob.PasswordHash != "h2" || !bob.IsAdmin() || len(bob.Boards) != 0 {
		t.Errorf("bob = %+v", bob)
	}
	raw := string(m.Raw())
	for _, want := range []string{"# top comment stays", "# boards comment stays", "# mods comment stays", "#  - name: example", "bump_limit: 100"} {
		if !strings.Contains(raw, want) {
			t.Errorf("lost %q in:\n%s", want, raw)
		}
	}
	// verify can refuse the result, leaving the file alone.
	boom := errors.New("no")
	err = m.PutModerator(ModeratorEdit{Name: "carol", PasswordHash: "h", Role: RoleAdmin}, func(*Config) error { return boom })
	if !errors.Is(err, boom) {
		t.Fatalf("verify err = %v", err)
	}
	if _, ok := m.Get().Moderator("carol"); ok {
		t.Error("carol saved despite verify failure")
	}
	// A mod without boards is rejected by Validate.
	if err := m.PutModerator(ModeratorEdit{Name: "dave", PasswordHash: "h", Role: RoleMod}, nil); err == nil {
		t.Error("mod without boards accepted")
	}
	if err := m.DeleteModerator("alice", nil); err != nil {
		t.Fatal(err)
	}
	if err := m.DeleteModerator("alice", nil); err == nil {
		t.Error("double delete accepted")
	}
	if n := len(m.Get().Moderators); n != 1 {
		t.Errorf("after delete: %d mods", n)
	}
}

func TestPutBoard(t *testing.T) {
	m := openFixture(t)
	ov, ok := m.BoardOverrides("b")
	if !ok || ov["bump_limit"] != "100" || ov["pages"] != "" {
		t.Fatalf("overrides = %v %v", ov, ok)
	}
	err := m.PutBoard(BoardEdit{Name: "b", Title: "Rnd", Overrides: map[string]string{
		"pages": "5", "retain": "48h", "require_file_for_thread": "true", "allowed_mime": "image/*, video/webm",
	}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := m.Get().Board("b")
	if b.Title != "Rnd" || b.Pages != 5 || b.BumpLimit != 300 || b.Retain.Hours() != 48 || !b.RequireFileForThread || len(b.AllowedMIME) != 2 {
		t.Errorf("b = %+v", b)
	}
	ov, _ = m.BoardOverrides("b")
	if _, has := ov["bump_limit"]; has {
		t.Error("bump_limit override not dropped")
	}
	if ov["allowed_mime"] != "image/*, video/webm" || ov["retain"] != "48h" {
		t.Errorf("overrides = %v", ov)
	}
	// "*" writes an explicit empty list (allow everything).
	if err := m.PutBoard(BoardEdit{Name: "b", Overrides: map[string]string{"allowed_mime": "*"}}, nil); err != nil {
		t.Fatal(err)
	}
	ov, _ = m.BoardOverrides("b")
	if ov["allowed_mime"] != "*" || !strings.Contains(string(m.Raw()), "allowed_mime: []") {
		t.Errorf("star: %v\n%s", ov, m.Raw())
	}
	bad := map[string]string{"pages": "x", "retain": "soon", "require_file_for_thread": "maybe", "allowed_mime": ","}
	for k, v := range bad {
		if err := m.PutBoard(BoardEdit{Name: "b", Overrides: map[string]string{k: v}}, nil); err == nil {
			t.Errorf("%s=%q accepted", k, v)
		}
	}
	if err := m.PutBoard(BoardEdit{Name: "Bad Name"}, nil); err == nil {
		t.Error("bad board name accepted")
	}
	if err := m.PutBoard(BoardEdit{Name: "new", Title: "New"}, nil); err != nil {
		t.Fatal(err)
	}
	if len(m.Get().Boards) != 3 {
		t.Errorf("boards = %+v", m.Get().Boards)
	}
	if _, err := m.DeleteBoard("new", nil); err != nil {
		t.Fatal(err)
	}
	if _, ok := m.Get().Board("new"); ok {
		t.Error("new still present")
	}
	if _, err := m.DeleteBoard("new", nil); err == nil {
		t.Error("double delete accepted")
	}
}

func TestDeleteBoardUnassignsMods(t *testing.T) {
	m := openFixture(t)
	for _, e := range []ModeratorEdit{
		{Name: "admin", PasswordHash: "h", Role: RoleAdmin},
		{Name: "only-k", PasswordHash: "h", Role: RoleMod, Boards: []string{"k"}},
		{Name: "both", PasswordHash: "h", Role: RoleMod, Boards: []string{"b", "k"}},
		{Name: "star", PasswordHash: "h", Role: RoleMod, Boards: []string{"*"}},
	} {
		if err := m.PutModerator(e, nil); err != nil {
			t.Fatal(err)
		}
	}
	if got := m.Get().ModsOnlyOn("k"); len(got) != 1 || got[0] != "only-k" {
		t.Errorf("ModsOnlyOn = %v", got)
	}
	removed, err := m.DeleteBoard("k", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(removed) != 1 || removed[0] != "only-k" {
		t.Errorf("removed = %v", removed)
	}
	cfg := m.Get()
	if _, ok := cfg.Moderator("only-k"); ok {
		t.Error("only-k still present")
	}
	both, _ := cfg.Moderator("both")
	if len(both.Boards) != 1 || both.Boards[0] != "b" {
		t.Errorf("both.Boards = %v", both.Boards)
	}
	star, _ := cfg.Moderator("star")
	if len(star.Boards) != 1 || star.Boards[0] != "*" {
		t.Errorf("star.Boards = %v", star.Boards)
	}
	if a, _ := cfg.Moderator("admin"); !a.IsAdmin() {
		t.Error("admin changed")
	}
}

func TestSettingText(t *testing.T) {
	s := DefaultBoardSettings()
	if got := SettingText(s, "retain"); got != "168h" {
		t.Errorf("retain = %q", got)
	}
	if got := SettingText(s, "max_age"); got != "0s" {
		t.Errorf("max_age = %q", got)
	}
	if got := SettingText(s, "allowed_mime"); got != "*" {
		t.Errorf("allowed_mime = %q", got)
	}
}
