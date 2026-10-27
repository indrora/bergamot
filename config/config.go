// Package config loads and hot-reloads the instance configuration.
package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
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

	Boards     []Board     `yaml:"boards"`
	Moderators []Moderator `yaml:"moderators"`
	Uploads    Uploads     `yaml:"uploads"`
}

// Board configures one board.
type Board struct {
	// Name is the URL slug, e.g. "b". Letters, digits, dashes only.
	Name  string `yaml:"name"`
	Title string `yaml:"title"`
	// Description is shown under the board title.
	Description string `yaml:"description"`

	ThreadsPerPage int `yaml:"threads_per_page"`
	Pages          int `yaml:"pages"`
	// BumpLimit is the number of replies after which a thread stops bumping.
	BumpLimit int `yaml:"bump_limit"`
	// MaxAge is how long a thread lives after its last bump. 0 = forever.
	MaxAge time.Duration `yaml:"max_age"`
	// Grace is how long a thread that has fallen off the last page is kept
	// before being culled.
	Grace time.Duration `yaml:"grace"`
	// RepliesShown is the number of recent replies shown on the index page.
	RepliesShown int `yaml:"replies_shown"`
	// MaxBody is the maximum body length in runes.
	MaxBody int `yaml:"max_body"`
	// RequireFileForThread forces an upload on new threads.
	RequireFileForThread bool `yaml:"require_file_for_thread"`
	// AllowedMIME restricts uploads on this board; empty allows all.
	AllowedMIME []string `yaml:"allowed_mime"`
}

// Moderator is an admin login.
type Moderator struct {
	Name string `yaml:"name"`
	// PasswordHash is a bcrypt hash. Use `bergamot --hash-password`.
	PasswordHash string `yaml:"password_hash"`
	// Capcode is appended to the moderator's posts, e.g. "Mod".
	Capcode string `yaml:"capcode"`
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

// Default returns a sensible starting configuration.
func Default() *Config {
	return &Config{
		SiteName: "bergamot",
		Boards: []Board{{
			Name:           "b",
			Title:          "Random",
			Description:    "The default board.",
			ThreadsPerPage: 10,
			Pages:          10,
			BumpLimit:      300,
			MaxAge:         0,
			Grace:          24 * time.Hour,
			RepliesShown:   3,
			MaxBody:        4000,
		}},
		Uploads: Uploads{
			MaxSize:       8 << 20,
			StripMetadata: true,
			FilterTimeout: 30 * time.Second,
		},
	}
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
	}
	for i, m := range c.Moderators {
		if m.Name == "" || m.PasswordHash == "" {
			return fmt.Errorf("moderator %d: name and password_hash are required", i)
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

// WriteDefault writes a fresh default config with the given secret. It
// refuses to overwrite an existing file.
func WriteDefault(path, secret string) error {
	if _, err := os.Stat(path); err == nil {
		return fmt.Errorf("%s already exists", path)
	}
	c := Default()
	c.Secret = secret
	data, err := yaml.Marshal(c)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o600)
}
