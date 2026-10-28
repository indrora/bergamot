package store

import "time"

// Thread is the per-thread record. Its ID equals the OP post's ID.
type Thread struct {
	ID    uint64 `json:"id"`
	Board string `json:"board"`

	Created time.Time `json:"created"`
	// Bumped is the time of the last bumping reply (or creation).
	Bumped time.Time `json:"bumped"`
	// Replies counts non-OP posts, hidden ones included.
	Replies int `json:"replies"`

	Sticky bool `json:"sticky"`
	Locked bool `json:"locked"`
	// Hidden threads are culled or moderated: invisible to the public,
	// visible to moderators.
	Hidden bool `json:"hidden"`
	// HiddenReason records why a thread was hidden (pruner or moderator).
	HiddenReason string `json:"hidden_reason,omitempty"`
	// HiddenAt is when it was hidden; the reaper measures retention from
	// it. Zero on records from before it existed (Bumped is used then).
	HiddenAt time.Time `json:"hidden_at,omitzero"`
	// MaxAge overrides the board age limit when non-zero and shorter.
	MaxAge time.Duration `json:"max_age,omitempty"`
}

// Post is a single post, OP or reply.
type Post struct {
	ID     uint64 `json:"id"`
	Board  string `json:"board"`
	Thread uint64 `json:"thread"`

	Name    string `json:"name"`
	Trip    string `json:"trip,omitempty"`
	Capcode string `json:"capcode,omitempty"`
	Subject string `json:"subject,omitempty"`
	// Body is the raw text as submitted. Rendering happens at display time.
	Body string `json:"body"`
	Sage bool   `json:"sage"`

	Created time.Time `json:"created"`

	// Poster identity, kept for moderation and later analysis.
	IP      string `json:"ip"`
	IPHash  string `json:"ip_hash"`
	Session string `json:"session"`

	Upload *Upload `json:"upload,omitempty"`

	Hidden       bool      `json:"hidden"`
	HiddenReason string    `json:"hidden_reason,omitempty"`
	HiddenAt     time.Time `json:"hidden_at,omitzero"` // see Thread.HiddenAt
}

// Upload describes a stored file. Files live on disk as <UUID><Ext>.
type Upload struct {
	UUID string `json:"uuid"`
	// Ext includes the leading dot and is derived from the sniffed MIME.
	Ext string `json:"ext"`
	// Name is the original filename as submitted, sanitized.
	Name string `json:"name"`
	MIME string `json:"mime"`
	Size int64  `json:"size"`
	// Hash is the hex SHA-256 of the stored bytes.
	Hash string `json:"hash"`

	Board string `json:"board"`
	Post  uint64 `json:"post"`
}

// Ban blocks an IP from posting.
type Ban struct {
	IP      string    `json:"ip"`
	Reason  string    `json:"reason"`
	By      string    `json:"by"`
	Created time.Time `json:"created"`
	// Expires zero means permanent.
	Expires time.Time `json:"expires,omitzero"`
}

// Active reports whether the ban is still in force.
func (b *Ban) Active(now time.Time) bool {
	if b == nil {
		return false
	}
	return b.Expires.IsZero() || now.Before(b.Expires)
}

// HashBlock is a blocklisted upload hash.
type HashBlock struct {
	Hash    string    `json:"hash"`
	Reason  string    `json:"reason"`
	By      string    `json:"by"`
	Created time.Time `json:"created"`
}
