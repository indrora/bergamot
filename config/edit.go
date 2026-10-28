package config

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"gopkg.in/yaml.v3"
)

// Structured edits to the config file, used by the admin staff and board
// pages. They work on the YAML document tree rather than on the Config
// struct so that comments, key order and everything outside the edited
// entry survive a round trip. Only the entry being changed is rewritten,
// and comments inside that one entry are lost.

// editMu serialises read-modify-write cycles across all Managers; two
// admins saving at once must not lose each other's change.
var editMu sync.Mutex

// Update loads the current file as a node tree, applies edit, re-validates
// the result (plus verify, if given, for invariants Validate does not
// know about), and writes and reloads it. The file is untouched on error.
func (m *Manager) Update(edit func(doc *yaml.Node) error, verify func(*Config) error) error {
	if m == nil || edit == nil {
		return errors.New("config: nil update")
	}
	editMu.Lock()
	defer editMu.Unlock()

	var doc yaml.Node
	if err := yaml.Unmarshal(m.Raw(), &doc); err != nil {
		return fmt.Errorf("parse config: %w", err)
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 {
		// An empty file: start a fresh document with an empty mapping.
		doc = yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{{Kind: yaml.MappingNode, Tag: "!!map"}}}
	}
	if doc.Content[0].Kind != yaml.MappingNode {
		return errors.New("config: top level is not a mapping")
	}
	if err := edit(&doc); err != nil {
		return err
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(&doc); err != nil {
		return fmt.Errorf("encode config: %w", err)
	}
	if err := enc.Close(); err != nil {
		return fmt.Errorf("encode config: %w", err)
	}
	cfg, err := Parse(buf.Bytes())
	if err != nil {
		return err
	}
	if verify != nil {
		if err := verify(cfg); err != nil {
			return err
		}
	}
	return m.write(buf.Bytes())
}

// write replaces the file atomically and reloads. Callers have validated
// data already.
func (m *Manager) write(data []byte) error {
	tmp := m.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return fmt.Errorf("write config: %w", err)
	}
	if err := os.Rename(tmp, m.path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("replace config: %w", err)
	}
	return m.Reload()
}

// --- node helpers ----------------------------------------------------------

// mapIndex returns the position of key's value node in mapping m, or -1.
func mapIndex(m *yaml.Node, key string) int {
	if m == nil || m.Kind != yaml.MappingNode {
		return -1
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return i + 1
		}
	}
	return -1
}

// mapGet returns key's value node, or nil.
func mapGet(m *yaml.Node, key string) *yaml.Node {
	if i := mapIndex(m, key); i >= 0 {
		return m.Content[i]
	}
	return nil
}

// mapSet replaces key's value, or appends the pair when key is absent.
func mapSet(m *yaml.Node, key string, v *yaml.Node) {
	if i := mapIndex(m, key); i >= 0 {
		// Keep the comments that hang off the old value.
		v.HeadComment, v.LineComment, v.FootComment = m.Content[i].HeadComment, m.Content[i].LineComment, m.Content[i].FootComment
		m.Content[i] = v
		return
	}
	m.Content = append(m.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}, v)
}

// mapDel removes key and its value, if present.
func mapDel(m *yaml.Node, key string) {
	if i := mapIndex(m, key); i >= 0 {
		m.Content = append(m.Content[:i-1], m.Content[i+1:]...)
	}
}

// seqOf returns the sequence under key in mapping m, creating it (or
// replacing a null / "[]" placeholder) when needed.
func seqOf(m *yaml.Node, key string) *yaml.Node {
	if v := mapGet(m, key); v != nil && v.Kind == yaml.SequenceNode {
		// A flow-style "[]" would render the entries inline; switch to
		// block style once there is content.
		v.Style = 0
		return v
	}
	seq := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
	mapSet(m, key, seq)
	return seq
}

// findNamed returns the index of the mapping in seq whose "name" is name.
func findNamed(seq *yaml.Node, name string) int {
	if seq == nil {
		return -1
	}
	for i, e := range seq.Content {
		if e.Kind == yaml.MappingNode {
			if v := mapGet(e, "name"); v != nil && v.Value == name {
				return i
			}
		}
	}
	return -1
}

// scalar builds a typed scalar node from a Go value.
func scalar(v any) *yaml.Node {
	n := &yaml.Node{}
	if err := n.Encode(v); err != nil {
		// Encode only fails for unencodable types; a string always works.
		_ = n.Encode(fmt.Sprint(v))
	}
	return n
}

// stringSeq builds a flow-style sequence of strings ([a, b]).
func stringSeq(items []string) *yaml.Node {
	n := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Style: yaml.FlowStyle}
	for _, s := range items {
		n.Content = append(n.Content, scalar(s))
	}
	return n
}

// --- moderators ------------------------------------------------------------

// ModeratorEdit is a staff entry as submitted by the admin pages.
type ModeratorEdit struct {
	Name string
	// PasswordHash replaces the stored hash; empty keeps the existing one
	// (and is an error for a new entry, caught by Validate).
	PasswordHash string
	Role         string
	Capcode      string
	Boards       []string
}

// PutModerator adds or replaces the entry named e.Name. verify runs on the
// resulting config, typically to make sure an admin is left.
func (m *Manager) PutModerator(e ModeratorEdit, verify func(*Config) error) error {
	e.Name = strings.TrimSpace(e.Name)
	if e.Name == "" {
		return errors.New("moderator: name is required")
	}
	return m.Update(func(doc *yaml.Node) error {
		seq := seqOf(doc.Content[0], "moderators")
		var entry *yaml.Node
		if i := findNamed(seq, e.Name); i >= 0 {
			entry = seq.Content[i]
		} else {
			entry = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
			seq.Content = append(seq.Content, entry)
		}
		mapSet(entry, "name", scalar(e.Name))
		if e.PasswordHash != "" {
			mapSet(entry, "password_hash", scalar(e.PasswordHash))
		}
		mapSet(entry, "role", scalar(e.Role))
		if e.Capcode != "" {
			mapSet(entry, "capcode", scalar(e.Capcode))
		} else {
			mapDel(entry, "capcode")
		}
		if e.Role == RoleMod && len(e.Boards) > 0 {
			mapSet(entry, "boards", stringSeq(e.Boards))
		} else {
			// Admins moderate everything; a board list would only mislead.
			mapDel(entry, "boards")
		}
		return nil
	}, verify)
}

// DeleteModerator removes the entry named name.
func (m *Manager) DeleteModerator(name string, verify func(*Config) error) error {
	return m.Update(func(doc *yaml.Node) error {
		seq := mapGet(doc.Content[0], "moderators")
		i := findNamed(seq, name)
		if i < 0 {
			return fmt.Errorf("moderator %q: not found", name)
		}
		seq.Content = append(seq.Content[:i], seq.Content[i+1:]...)
		return nil
	}, verify)
}

// --- boards ----------------------------------------------------------------

// Kinds of per-board setting, for form rendering and value checking.
const (
	KindInt      = "int"
	KindDuration = "duration"
	KindBool     = "bool"
	KindList     = "list" // comma-separated in forms, a sequence in YAML
	KindString   = "string"
)

// BoardKey describes one board_defaults key a board may override.
type BoardKey struct {
	Key, Kind, Help string
}

// BoardKeys lists the overridable settings in display order.
var BoardKeys = []BoardKey{
	{"threads_per_page", KindInt, "threads on each index page"},
	{"pages", KindInt, "index pages before threads fall off"},
	{"bump_limit", KindInt, "replies after which a thread stops bumping"},
	{"max_age", KindDuration, "thread lifetime after its last bump; 0s = forever"},
	{"grace", KindDuration, "how long a thread lingers after falling off the last page"},
	{"retain", KindDuration, "how long hidden posts are kept before the reaper deletes them; 0s = forever"},
	{"replies_shown", KindInt, "recent replies shown on the index page"},
	{"max_body", KindInt, "maximum post length in characters"},
	{"require_file_for_thread", KindBool, "new threads must have an upload"},
	{"allowed_mime", KindList, "upload types, e.g. image/*, video/webm; * = allow everything"},
	{"css", KindString, "extra stylesheet, e.g. b.css -> /static/b.css"},
}

// SettingText renders one BoardSettings field as the text a form shows.
func SettingText(s BoardSettings, key string) string {
	switch key {
	case "threads_per_page":
		return strconv.Itoa(s.ThreadsPerPage)
	case "pages":
		return strconv.Itoa(s.Pages)
	case "bump_limit":
		return strconv.Itoa(s.BumpLimit)
	case "max_age":
		return durText(s.MaxAge)
	case "grace":
		return durText(s.Grace)
	case "retain":
		return durText(s.Retain)
	case "replies_shown":
		return strconv.Itoa(s.RepliesShown)
	case "max_body":
		return strconv.Itoa(s.MaxBody)
	case "require_file_for_thread":
		return strconv.FormatBool(s.RequireFileForThread)
	case "allowed_mime":
		if len(s.AllowedMIME) == 0 {
			return "*"
		}
		return strings.Join(s.AllowedMIME, ", ")
	case "css":
		return s.CSS
	}
	return ""
}

// BoardEdit is a board as submitted by the admin pages.
type BoardEdit struct {
	Name, Title, Description string
	// Overrides holds the settings this board sets explicitly, keyed by
	// YAML key, as form text. Keys absent from the map are removed from the
	// board so it inherits board_defaults again.
	Overrides map[string]string
}

// settingNode converts form text for key into a typed YAML node.
func settingNode(k BoardKey, text string) (*yaml.Node, error) {
	text = strings.TrimSpace(text)
	switch k.Kind {
	case KindInt:
		n, err := strconv.Atoi(text)
		if err != nil || n < 0 {
			return nil, fmt.Errorf("%s: must be a whole number", k.Key)
		}
		return scalar(n), nil
	case KindDuration:
		d, err := time.ParseDuration(text)
		if err != nil || d < 0 {
			return nil, fmt.Errorf("%s: must be a duration like 24h or 0s", k.Key)
		}
		return scalar(durText(d)), nil
	case KindBool:
		b, err := strconv.ParseBool(text)
		if err != nil {
			return nil, fmt.Errorf("%s: must be true or false", k.Key)
		}
		return scalar(b), nil
	case KindList:
		if text == "*" {
			return stringSeq(nil), nil
		}
		var items []string
		for s := range strings.SplitSeq(text, ",") {
			if s = strings.TrimSpace(s); s != "" {
				items = append(items, s)
			}
		}
		if len(items) == 0 {
			return nil, fmt.Errorf("%s: list is empty; use * to allow everything", k.Key)
		}
		return stringSeq(items), nil
	default:
		return scalar(text), nil
	}
}

// PutBoard adds or replaces the board named e.Name. Settings not in
// e.Overrides are dropped from the entry.
func (m *Manager) PutBoard(e BoardEdit, verify func(*Config) error) error {
	e.Name = strings.TrimSpace(e.Name)
	if e.Name == "" {
		return errors.New("board: name is required")
	}
	// Convert first so a bad value fails before anything is touched.
	nodes := map[string]*yaml.Node{}
	for _, k := range BoardKeys {
		text, ok := e.Overrides[k.Key]
		if !ok || strings.TrimSpace(text) == "" {
			continue
		}
		n, err := settingNode(k, text)
		if err != nil {
			return err
		}
		nodes[k.Key] = n
	}
	return m.Update(func(doc *yaml.Node) error {
		seq := seqOf(doc.Content[0], "boards")
		var entry *yaml.Node
		if i := findNamed(seq, e.Name); i >= 0 {
			entry = seq.Content[i]
		} else {
			entry = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
			seq.Content = append(seq.Content, entry)
		}
		mapSet(entry, "name", scalar(e.Name))
		if e.Title != "" {
			mapSet(entry, "title", scalar(e.Title))
		} else {
			mapDel(entry, "title")
		}
		if e.Description != "" {
			mapSet(entry, "description", scalar(e.Description))
		} else {
			mapDel(entry, "description")
		}
		for _, k := range BoardKeys {
			if n, ok := nodes[k.Key]; ok {
				mapSet(entry, k.Key, n)
			} else {
				mapDel(entry, k.Key)
			}
		}
		return nil
	}, verify)
}

// DeleteBoard removes the board named name from the config and takes it
// out of every mod's board list. A mod whose list held only this board
// is removed as well, since a mod with no boards is not a valid entry;
// their names are returned so the caller can say so. Admins and "*" mods
// are untouched. The board's posts stay in the store unless the caller
// purges them.
func (m *Manager) DeleteBoard(name string, verify func(*Config) error) (removedMods []string, err error) {
	err = m.Update(func(doc *yaml.Node) error {
		removedMods = nil // Update may not retry, but keep this idempotent
		top := doc.Content[0]
		seq := mapGet(top, "boards")
		i := findNamed(seq, name)
		if i < 0 {
			return fmt.Errorf("board %q: not found", name)
		}
		seq.Content = append(seq.Content[:i], seq.Content[i+1:]...)

		mods := mapGet(top, "moderators")
		if mods == nil || mods.Kind != yaml.SequenceNode {
			return nil
		}
		kept := mods.Content[:0]
		for _, entry := range mods.Content {
			boards := mapGet(entry, "boards")
			if entry.Kind != yaml.MappingNode || boards == nil || boards.Kind != yaml.SequenceNode {
				kept = append(kept, entry)
				continue
			}
			had := len(boards.Content)
			left := boards.Content[:0]
			for _, b := range boards.Content {
				if b.Value != name {
					left = append(left, b)
				}
			}
			boards.Content = left
			if had > 0 && len(left) == 0 {
				// Only moderated this board: the entry cannot stay valid.
				if nm := mapGet(entry, "name"); nm != nil {
					removedMods = append(removedMods, nm.Value)
				}
				continue
			}
			kept = append(kept, entry)
		}
		mods.Content = kept
		return nil
	}, verify)
	if err != nil {
		return nil, err
	}
	return removedMods, nil
}

// ModsOnlyOn lists the mods whose board list is exactly the named board,
// i.e. the logins DeleteBoard would remove along with it.
func (c *Config) ModsOnlyOn(board string) []string {
	if c == nil {
		return nil
	}
	var out []string
	for i := range c.Moderators {
		m := &c.Moderators[i]
		if m.IsAdmin() {
			continue
		}
		only := len(m.Boards) > 0
		for _, b := range m.Boards {
			if b != board {
				only = false
				break
			}
		}
		if only {
			out = append(out, m.Name)
		}
	}
	return out
}

// BoardOverrides returns the settings the named board sets explicitly in
// the file, as form text keyed by YAML key, plus whether the board exists.
// Keys the board inherits from board_defaults are absent.
func (m *Manager) BoardOverrides(name string) (map[string]string, bool) {
	var doc yaml.Node
	if err := yaml.Unmarshal(m.Raw(), &doc); err != nil || len(doc.Content) == 0 {
		return nil, false
	}
	seq := mapGet(doc.Content[0], "boards")
	i := findNamed(seq, name)
	if i < 0 {
		return nil, false
	}
	entry := seq.Content[i]
	out := map[string]string{}
	for _, k := range BoardKeys {
		v := mapGet(entry, k.Key)
		if v == nil {
			continue
		}
		switch v.Kind {
		case yaml.SequenceNode:
			if len(v.Content) == 0 {
				out[k.Key] = "*"
				continue
			}
			var items []string
			for _, c := range v.Content {
				items = append(items, c.Value)
			}
			out[k.Key] = strings.Join(items, ", ")
		case yaml.ScalarNode:
			out[k.Key] = v.Value
		}
	}
	return out, true
}

// durText formats a duration the way the config file writes it: "24h",
// "30m", "0s", falling back to Go's long form for odd values.
func durText(d time.Duration) string {
	switch {
	case d == 0:
		return "0s"
	case d%time.Hour == 0:
		return strconv.FormatInt(int64(d/time.Hour), 10) + "h"
	case d%time.Minute == 0:
		return strconv.FormatInt(int64(d/time.Minute), 10) + "m"
	}
	return d.String()
}
