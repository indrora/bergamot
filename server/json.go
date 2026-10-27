package server

import (
	"time"

	"github.com/gofiber/fiber/v2"

	"github.com/indrora/bergamot/config"
	"github.com/indrora/bergamot/store"
	"github.com/indrora/bergamot/ui"
)

// The JSON API is the same set of URLs as the HTML site, selected by the
// Accept header. Anything that prefers application/json or text/json over
// text/html gets JSON; browsers and bare curl get HTML.

// WantsJSON reports whether the request asked for JSON.
func WantsJSON(c *fiber.Ctx) bool {
	switch c.Accepts("text/html", "application/json", "text/json") {
	case "application/json", "text/json":
		return true
	}
	return false
}

// JSONBoard is a board's public configuration.
type JSONBoard struct {
	Name           string `json:"name"`
	Title          string `json:"title"`
	Description    string `json:"description,omitempty"`
	ThreadsPerPage int    `json:"threads_per_page"`
	Pages          int    `json:"pages"`
	BumpLimit      int    `json:"bump_limit"`
	MaxBody        int    `json:"max_body"`
	// MaxAge is in seconds; 0 means no age limit.
	MaxAge int64 `json:"max_age"`
	// RequireFileForThread is true when new threads need an upload.
	RequireFileForThread bool `json:"require_file_for_thread"`
}

// JSONUpload describes an attached file.
type JSONUpload struct {
	URL  string `json:"url"`
	Name string `json:"name"`
	MIME string `json:"mime"`
	Size int64  `json:"size"`
	Hash string `json:"sha256"`
}

// JSONPost is a post. Body is the raw text; HTML is the rendered form.
type JSONPost struct {
	ID      uint64      `json:"id"`
	Thread  uint64      `json:"thread"`
	Board   string      `json:"board"`
	Name    string      `json:"name"`
	Trip    string      `json:"trip,omitempty"`
	Capcode string      `json:"capcode,omitempty"`
	Subject string      `json:"subject,omitempty"`
	Body    string      `json:"body"`
	HTML    string      `json:"html"`
	Sage    bool        `json:"sage"`
	Time    time.Time   `json:"time"`
	Upload  *JSONUpload `json:"upload,omitempty"`
	URL     string      `json:"url"`
	// Moderator-only fields.
	Hidden       bool   `json:"hidden,omitempty"`
	HiddenReason string `json:"hidden_reason,omitempty"`
	IP           string `json:"ip,omitempty"`
	Session      string `json:"session,omitempty"`
}

// JSONThread is thread metadata plus its posts.
type JSONThread struct {
	ID      uint64    `json:"id"`
	Board   string    `json:"board"`
	Created time.Time `json:"created"`
	Bumped  time.Time `json:"bumped"`
	Replies int       `json:"replies"`
	Sticky  bool      `json:"sticky"`
	Locked  bool      `json:"locked"`
	URL     string    `json:"url"`
	// Omitted is how many replies were left out of an index listing.
	Omitted int         `json:"omitted,omitempty"`
	Posts   []*JSONPost `json:"posts"`
	// Moderator-only fields.
	Hidden       bool   `json:"hidden,omitempty"`
	HiddenReason string `json:"hidden_reason,omitempty"`
	// MaxAge is the thread's own age limit in seconds, if a mod set one.
	MaxAge int64 `json:"max_age,omitempty"`
}

func jsonBoard(b *config.Board) *JSONBoard {
	if b == nil {
		return nil
	}
	return &JSONBoard{
		Name:                 b.Name,
		Title:                b.Title,
		Description:          b.Description,
		ThreadsPerPage:       b.ThreadsPerPage,
		Pages:                b.Pages,
		BumpLimit:            b.BumpLimit,
		MaxBody:              b.MaxBody,
		MaxAge:               int64(b.MaxAge / time.Second),
		RequireFileForThread: b.RequireFileForThread,
	}
}

func (s *Server) jsonPost(p *store.Post, resolve ui.LinkResolver, mod bool) *JSONPost {
	if p == nil {
		return nil
	}
	j := &JSONPost{
		ID:      p.ID,
		Thread:  p.Thread,
		Board:   p.Board,
		Name:    p.Name,
		Trip:    p.Trip,
		Capcode: p.Capcode,
		Subject: p.Subject,
		Body:    p.Body,
		HTML:    string(ui.Render(p.Body, resolve)),
		Sage:    p.Sage,
		Time:    p.Created.UTC(),
		URL:     threadHref(p.Board, p.Thread) + "#p" + uitoa(p.ID),
	}
	if j.Name == "" {
		j.Name = "Anonymous"
	}
	if p.Upload != nil {
		j.Upload = &JSONUpload{
			URL:  UploadHref(p.Upload),
			Name: p.Upload.Name,
			MIME: p.Upload.MIME,
			Size: p.Upload.Size,
			Hash: p.Upload.Hash,
		}
	}
	if mod {
		j.Hidden = p.Hidden
		j.HiddenReason = p.HiddenReason
		j.IP = p.IP
		j.Session = p.Session
	}
	return j
}

func (s *Server) jsonThread(t *store.Thread, posts []*store.Post, resolve ui.LinkResolver, mod bool) *JSONThread {
	if t == nil {
		return nil
	}
	j := &JSONThread{
		ID:      t.ID,
		Board:   t.Board,
		Created: t.Created.UTC(),
		Bumped:  t.Bumped.UTC(),
		Replies: t.Replies,
		Sticky:  t.Sticky,
		Locked:  t.Locked,
		URL:     threadHref(t.Board, t.ID),
		Posts:   make([]*JSONPost, 0, len(posts)),
	}
	for _, p := range posts {
		j.Posts = append(j.Posts, s.jsonPost(p, resolve, mod))
	}
	if mod {
		j.Hidden = t.Hidden
		j.HiddenReason = t.HiddenReason
		j.MaxAge = int64(t.MaxAge / time.Second)
	}
	return j
}

func uitoa(n uint64) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}
