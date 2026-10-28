// Package config loads and hot-reloads the instance configuration.
package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"gopkg.in/yaml.v3"
)

// Config is the top-level instance configuration.
type Config struct {
	// SiteName is shown in page titles and headers.
	SiteName string `yaml:"site_name"`
	// Secret salts secure tripcodes and signs admin sessions. Generated on
	// --init; keep it private.
	Secret string `yaml:"secret"`
	// TrustProxy enables reading the client IP from X-Forwarded-For.
	TrustProxy bool `yaml:"trust_proxy"`

	// BoardDefaults applies to every board unless the board overrides it.
	BoardDefaults BoardSettings `yaml:"board_defaults"`
	// Boards lists the boards. Each entry needs a name; every other key
	// is optional and falls back to BoardDefaults.
	Boards []Board `yaml:"boards"`

	Moderators []Moderator `yaml:"moderators"`
	Uploads    Uploads     `yaml:"uploads"`
}

// BoardSettings are the tunables shared between board_defaults and boards.
type BoardSettings struct {
	ThreadsPerPage int `yaml:"threads_per_page"`
	Pages          int `yaml:"pages"`
	// BumpLimit is the number of replies after which a thread stops bumping.
	BumpLimit int `yaml:"bump_limit"`
	// MaxAge is how long a thread lives after its last bump. 0 = forever.
	MaxAge time.Duration `yaml:"max_age"`
	// Grace is how long a thread that has fallen off the last page is kept
	// before being culled.
	Grace time.Duration `yaml:"grace"`
	// Retain is how long hidden (culled or moderated) content is kept
	// before the reaper deletes it and its files for good. 0 = forever.
	Retain time.Duration `yaml:"retain"`
	// RepliesShown is the number of recent replies shown on the index page.
	RepliesShown int `yaml:"replies_shown"`
	// MaxBody is the maximum body length in runes.
	MaxBody int `yaml:"max_body"`
	// RequireFileForThread forces an upload on new threads.
	RequireFileForThread bool `yaml:"require_file_for_thread"`
	// AllowedMIME restricts uploads on this board; empty allows all.
	AllowedMIME []string `yaml:"allowed_mime"`
	// CSS is an extra stylesheet linked after the default one. A bare
	// filename is served from /static/ (the instance's static/ directory
	// is checked first); a value starting with "/" or "http" is used as is.
	CSS string `yaml:"css"`
}

// Board configures one board: its identity plus resolved settings.
type Board struct {
	// Name is the URL slug, e.g. "b". Letters, digits, dashes only.
	Name  string `yaml:"name"`
	Title string `yaml:"title"`
	// Description is shown under the board title.
	Description string `yaml:"description"`

	BoardSettings `yaml:",inline"`
}

// CSSHref returns the URL for the board's extra stylesheet, or "".
func (b *Board) CSSHref() string {
	if b == nil || b.CSS == "" {
		return ""
	}
	if strings.HasPrefix(b.CSS, "/") || strings.HasPrefix(b.CSS, "http://") || strings.HasPrefix(b.CSS, "https://") {
		return b.CSS
	}
	return "/static/" + b.CSS
}

// Moderator roles.
const (
	// RoleAdmin may do anything, on every board and site-wide.
	RoleAdmin = "admin"
	// RoleMod may act on posts and threads of the boards it is assigned.
	RoleMod = "mod"
)

// Moderator is a staff login.
type Moderator struct {
	Name string `yaml:"name"`
	// PasswordHash is a bcrypt hash. Use `bergamot --hash-password`.
	PasswordHash string `yaml:"password_hash"`
	// Capcode is appended to the moderator's posts, e.g. "Mod".
	Capcode string `yaml:"capcode"`
	// Role is RoleAdmin or RoleMod. Left empty it means admin, so configs
	// from before roles existed keep working; Validate fills it in.
	Role string `yaml:"role"`
	// Boards lists the boards a mod may moderate. "*" means every board.
	// Ignored for admins, who moderate everything.
	Boards []string `yaml:"boards"`
}

// IsAdmin reports whether the moderator holds the admin role.
func (m *Moderator) IsAdmin() bool { return m != nil && m.Role == RoleAdmin }

// Moderates reports whether the moderator may act on the named board.
func (m *Moderator) Moderates(board string) bool {
	if m == nil || board == "" {
		return false
	}
	if m.IsAdmin() {
		return true
	}
	for _, b := range m.Boards {
		if b == "*" || b == board {
			return true
		}
	}
	return false
}

// Uploads configures the upload pipeline.
type Uploads struct {
	// MaxSize is the upload size cap in bytes.
	MaxSize int64 `yaml:"max_size"`
	// StripMetadata removes EXIF/text chunks from JPEG and PNG.
	StripMetadata bool `yaml:"strip_metadata"`
	// FilterScript, if set, is run with the temp file path as its argument.
	FilterScript string `yaml:"filter_script"`
	// FilterTimeout bounds the script's run time.
	FilterTimeout time.Duration `yaml:"filter_timeout"`
}

// DefaultBoardSettings are the built-in fallbacks under board_defaults.
func DefaultBoardSettings() BoardSettings {
	return BoardSettings{
		ThreadsPerPage: 10,
		Pages:          10,
		BumpLimit:      300,
		MaxAge:         0,
		Grace:          24 * time.Hour,
		Retain:         7 * 24 * time.Hour,
		RepliesShown:   3,
		MaxBody:        4000,
	}
}

// Default returns a sensible starting configuration.
func Default() *Config {
	return &Config{
		SiteName:      "bergamot",
		BoardDefaults: DefaultBoardSettings(),
		Boards: []Board{{
			Name:        "b",
			Title:       "Random",
			Description: "The default board.",
		}},
		Uploads: Uploads{
			MaxSize:       8 << 20,
			StripMetadata: true,
			FilterTimeout: 30 * time.Second,
		},
	}
}

// UnmarshalYAML decodes the config so that each board starts from
// board_defaults and only the keys it mentions override them. Decoding a
// node into a pre-populated struct leaves absent keys alone, which is what
// makes explicit zero values (max_age: 0) work as overrides.
func (c *Config) UnmarshalYAML(n *yaml.Node) error {
	// Mirror of Config with boards left as raw nodes. Listed out rather
	// than inlined because yaml.v3 rejects a duplicated "boards" key.
	aux := struct {
		SiteName      string        `yaml:"site_name"`
		Secret        string        `yaml:"secret"`
		TrustProxy    bool          `yaml:"trust_proxy"`
		BoardDefaults BoardSettings `yaml:"board_defaults"`
		Boards        []yaml.Node   `yaml:"boards"`
		Moderators    []Moderator   `yaml:"moderators"`
		Uploads       Uploads       `yaml:"uploads"`
	}{
		// Start from built-in defaults so a missing board_defaults works.
		BoardDefaults: DefaultBoardSettings(),
	}
	if err := n.Decode(&aux); err != nil {
		return err
	}
	c.SiteName = aux.SiteName
	c.Secret = aux.Secret
	c.TrustProxy = aux.TrustProxy
	c.BoardDefaults = aux.BoardDefaults
	c.Moderators = aux.Moderators
	c.Uploads = aux.Uploads
	c.Boards = make([]Board, 0, len(aux.Boards))
	for i := range aux.Boards {
		b := Board{BoardSettings: c.BoardDefaults}
		if err := aux.Boards[i].Decode(&b); err != nil {
			return fmt.Errorf("board %d: %w", i, err)
		}
		c.Boards = append(c.Boards, b)
	}
	return nil
}

// Validate checks the configuration for problems that would break the server
// and fills zero values with defaults.
func (c *Config) Validate() error {
	if c == nil {
		return errors.New("nil config")
	}
	if c.Secret == "" {
		return errors.New("secret must be set")
	}
	seen := map[string]bool{}
	for i := range c.Boards {
		b := &c.Boards[i]
		if b.Name == "" {
			return fmt.Errorf("board %d: name is empty", i)
		}
		for _, r := range b.Name {
			if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-') {
				return fmt.Errorf("board %q: name may only contain a-z, 0-9, -", b.Name)
			}
		}
		if seen[b.Name] {
			return fmt.Errorf("board %q: duplicate name", b.Name)
		}
		seen[b.Name] = true
		if b.ThreadsPerPage <= 0 {
			b.ThreadsPerPage = 10
		}
		if b.Pages <= 0 {
			b.Pages = 10
		}
		if b.BumpLimit <= 0 {
			b.BumpLimit = 300
		}
		if b.RepliesShown < 0 {
			b.RepliesShown = 0
		}
		if b.MaxBody <= 0 {
			b.MaxBody = 4000
		}
		if b.Title == "" {
			b.Title = b.Name
		}
		if strings.Contains(b.CSS, "..") {
			return fmt.Errorf("board %q: css must not contain '..'", b.Name)
		}
	}
	modNames := map[string]bool{}
	for i := range c.Moderators {
		m := &c.Moderators[i]
		if m.Name == "" || m.PasswordHash == "" {
			return fmt.Errorf("moderator %d: name and password_hash are required", i)
		}
		if modNames[m.Name] {
			return fmt.Errorf("moderator %q: duplicate name", m.Name)
		}
		modNames[m.Name] = true
		switch m.Role {
		case "":
			m.Role = RoleAdmin // pre-roles configs had only full-access logins
		case RoleAdmin, RoleMod:
		default:
			return fmt.Errorf("moderator %q: role must be %q or %q", m.Name, RoleAdmin, RoleMod)
		}
		if m.Role == RoleMod {
			if len(m.Boards) == 0 {
				return fmt.Errorf("moderator %q: a mod needs at least one board (or \"*\")", m.Name)
			}
			for _, b := range m.Boards {
				if b != "*" && !seen[b] {
					return fmt.Errorf("moderator %q: no such board %q", m.Name, b)
				}
			}
		}
	}
	if c.Uploads.MaxSize <= 0 {
		c.Uploads.MaxSize = 8 << 20
	}
	if c.Uploads.FilterTimeout <= 0 {
		c.Uploads.FilterTimeout = 30 * time.Second
	}
	return nil
}

// Board looks up a board by name.
func (c *Config) Board(name string) (*Board, bool) {
	if c == nil {
		return nil, false
	}
	for i := range c.Boards {
		if c.Boards[i].Name == name {
			return &c.Boards[i], true
		}
	}
	return nil, false
}

// Moderator looks up a moderator by name.
func (c *Config) Moderator(name string) (*Moderator, bool) {
	if c == nil {
		return nil, false
	}
	for i := range c.Moderators {
		if c.Moderators[i].Name == name {
			return &c.Moderators[i], true
		}
	}
	return nil, false
}

// Parse decodes and validates YAML.
func Parse(data []byte) (*Config, error) {
	c := &Config{}
	if err := yaml.Unmarshal(data, c); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}
	if err := c.Validate(); err != nil {
		return nil, err
	}
	return c, nil
}

// Manager holds the live configuration and reloads it from disk.
type Manager struct {
	path string

	mu      sync.RWMutex
	cur     *Config
	raw     []byte
	modTime time.Time

	// OnReload is called after a successful reload. May be nil.
	OnReload func(*Config)
	// Logf receives reload diagnostics. May be nil.
	Logf func(format string, args ...any)
}

// Open loads the configuration at path.
func Open(path string) (*Manager, error) {
	m := &Manager{path: path}
	if err := m.Reload(); err != nil {
		return nil, err
	}
	return m, nil
}

// Path returns the config file path.
func (m *Manager) Path() string { return m.path }

// Get returns the current configuration. Callers must not mutate it.
func (m *Manager) Get() *Config {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.cur
}

// Raw returns the current file contents as last loaded.
func (m *Manager) Raw() []byte {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return append([]byte(nil), m.raw...)
}

// Reload re-reads the file. On failure the previous config stays in place.
func (m *Manager) Reload() error {
	data, err := os.ReadFile(m.path)
	if err != nil {
		return fmt.Errorf("read config: %w", err)
	}
	c, err := Parse(data)
	if err != nil {
		return err
	}
	st, err := os.Stat(m.path)
	if err != nil {
		return err
	}
	m.mu.Lock()
	m.cur = c
	m.raw = data
	m.modTime = st.ModTime()
	m.mu.Unlock()
	if m.OnReload != nil {
		m.OnReload(c)
	}
	return nil
}

// Save validates, writes the file atomically, then reloads.
func (m *Manager) Save(data []byte) error {
	if _, err := Parse(data); err != nil {
		return err
	}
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

// Watch polls the file's mtime and reloads on change until done is closed.
// Polling is cheap and avoids a platform-specific watcher dependency.
func (m *Manager) Watch(interval time.Duration, done <-chan struct{}) {
	if interval <= 0 {
		interval = 5 * time.Second
	}
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-done:
			return
		case <-t.C:
			st, err := os.Stat(m.path)
			if err != nil {
				continue
			}
			m.mu.RLock()
			changed := !st.ModTime().Equal(m.modTime)
			m.mu.RUnlock()
			if !changed {
				continue
			}
			if err := m.Reload(); err != nil {
				if m.Logf != nil {
					m.Logf("config reload failed, keeping previous: %v", err)
				}
				// Record the mtime so we don't log on every tick.
				m.mu.Lock()
				m.modTime = st.ModTime()
				m.mu.Unlock()
				continue
			}
			if m.Logf != nil {
				m.Logf("config reloaded from %s", m.path)
			}
		}
	}
}

// defaultTemplate is written by --init. It is a template rather than a
// Marshal of Default() so the file carries comments.
const defaultTemplate = `# bergamot instance configuration. Reloaded live when this file changes.
site_name: bergamot

# Salts secure tripcodes and signs moderator sessions. Keep it private.
secret: %q

# Set to true behind a reverse proxy that sets X-Forwarded-For.
trust_proxy: false

# Settings every board inherits. A board may override any of these.
board_defaults:
  threads_per_page: 10
  pages: 10
  bump_limit: 300
  max_age: 0s        # thread lifetime after its last bump; 0s = forever
  grace: 24h         # how long a thread lingers after falling off the last page
  retain: 168h       # how long hidden posts are kept before the reaper deletes them; 0s = forever
  replies_shown: 3
  max_body: 4000
  require_file_for_thread: false
  allowed_mime: []   # empty = allow everything; e.g. ["image/*", "video/webm"]
  css: ""            # extra stylesheet, e.g. "b.css" -> /static/b.css

boards:
  - name: b
    title: Random
    description: The default board.

# Add moderators with hashes from: bergamot --hash-password.
# role: admin (everything, everywhere; the default when omitted) or
#       mod   (posts and threads on the boards listed under boards:)
moderators: []
#  - name: alice
#    password_hash: "$2a$10$..."
#    role: admin
#    capcode: Admin
#  - name: bob
#    password_hash: "$2a$10$..."
#    role: mod
#    boards: [b]          # or ["*"] for every board
#    capcode: Mod

uploads:
  max_size: 8388608
  strip_metadata: true
  filter_script: ""   # run with the temp file path; exit 0 accepts
  filter_timeout: 30s
`

// WriteDefault writes a fresh commented config with the given secret. It
// refuses to overwrite an existing file.
func WriteDefault(path, secret string) error {
	if _, err := os.Stat(path); err == nil {
		return fmt.Errorf("%s already exists", path)
	}
	data := fmt.Appendf(nil, defaultTemplate, secret)
	if _, err := Parse(data); err != nil {
		return fmt.Errorf("default config does not parse: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o600)
}
