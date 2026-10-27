package server

import (
	"fmt"
	"html/template"
	"net/url"
	"strings"
	"time"

	"github.com/indrora/bergamot/config"
	"github.com/indrora/bergamot/store"
	"github.com/indrora/bergamot/ui"
)

// PostView is a post prepared for the template.
type PostView struct {
	ID        uint64
	Board     string
	IsOP      bool
	Name      string
	Trip      string
	Capcode   string
	Subject   string
	Body      template.HTML
	Time      string
	Permalink string
	ReplyLink string
	Upload    *UploadView
	Hidden    bool
	// HiddenReason, Sticky, Locked are shown only on OPs / to mods.
	HiddenReason string
	Sticky       bool
	Locked       bool
	// Mod-only fields.
	Mod       bool
	AdminBase string
	CSRF      string
	Back      string
	IP        string
	Session   string
}

// UploadView is an upload prepared for the template.
type UploadView struct {
	Href    string
	Name    string
	MIME    string
	Size    int64
	IsImage bool
}

// ThreadView is a thread on the board index.
type ThreadView struct {
	OP      *PostView
	Replies []*PostView
	Omitted int
}

// PageLink is one entry in the pager.
type PageLink struct {
	Number  int
	Href    string
	Current bool
}

func threadHref(board string, thread uint64) string {
	return fmt.Sprintf("/%s/thread/%d", board, thread)
}

// UploadHref builds the canonical URL for an upload. The filename is part
// of the URL and the handler refuses any other name for the same UUID.
func UploadHref(u *store.Upload) string {
	if u == nil {
		return ""
	}
	return "/uploads/" + u.UUID + "/" + url.PathEscape(u.Name)
}

// resolver builds a >>123 link resolver scoped to a board. Links into the
// current thread are anchors; others go to the owning thread.
func (s *Server) resolver(board string, current uint64) ui.LinkResolver {
	return func(id uint64) (string, bool) {
		tid, err := s.Store.ThreadOf(board, id)
		if err != nil {
			return "", false
		}
		if tid == current {
			return fmt.Sprintf("#p%d", id), true
		}
		return fmt.Sprintf("%s#p%d", threadHref(board, tid), id), true
	}
}

// postView converts a stored post.
func (s *Server) postView(p *store.Post, t *store.Thread, resolve ui.LinkResolver, mc modCtx) *PostView {
	if p == nil {
		return nil
	}
	v := &PostView{
		ID:        p.ID,
		Board:     p.Board,
		IsOP:      p.ID == p.Thread,
		Name:      p.Name,
		Trip:      p.Trip,
		Capcode:   p.Capcode,
		Subject:   p.Subject,
		Body:      ui.Render(p.Body, resolve),
		Time:      p.Created.UTC().Format("2006-01-02 15:04:05"),
		Permalink: fmt.Sprintf("%s#p%d", threadHref(p.Board, p.Thread), p.ID),
		ReplyLink: fmt.Sprintf("%s#f-body", threadHref(p.Board, p.Thread)),
		Hidden:    p.Hidden,
		Mod:       mc.Mod,
		AdminBase: s.AdminBase,
		CSRF:      mc.CSRF,
		Back:      mc.Back,
	}
	if v.Name == "" {
		v.Name = "Anonymous"
	}
	if p.Hidden {
		v.HiddenReason = p.HiddenReason
	}
	if t != nil && v.IsOP {
		v.Sticky = t.Sticky
		v.Locked = t.Locked
		if t.Hidden {
			v.Hidden = true
			v.HiddenReason = t.HiddenReason
		}
	}
	if mc.Mod {
		v.IP = p.IP
		v.Session = p.Session
	}
	if p.Upload != nil {
		v.Upload = &UploadView{
			Href:    UploadHref(p.Upload),
			Name:    p.Upload.Name,
			MIME:    p.Upload.MIME,
			Size:    p.Upload.Size,
			IsImage: strings.HasPrefix(p.Upload.MIME, "image/"),
		}
	}
	return v
}

// pager builds the page links for a board.
func pager(board *config.Board, total, current int) []PageLink {
	if board == nil {
		return nil
	}
	pages := (total + board.ThreadsPerPage - 1) / board.ThreadsPerPage
	if pages < 1 {
		pages = 1
	}
	if pages > board.Pages {
		pages = board.Pages
	}
	out := make([]PageLink, 0, pages)
	for i := 1; i <= pages; i++ {
		href := fmt.Sprintf("/%s/", board.Name)
		if i > 1 {
			href = fmt.Sprintf("/%s/%d", board.Name, i)
		}
		out = append(out, PageLink{Number: i, Href: href, Current: i == current})
	}
	return out
}

// isExpired mirrors the pruner's age rule for display decisions.
func isExpired(b *config.Board, t *store.Thread, now time.Time) bool {
	if b == nil || t == nil {
		return false
	}
	max := b.MaxAge
	if t.MaxAge > 0 && (max == 0 || t.MaxAge < max) {
		max = t.MaxAge
	}
	return max > 0 && now.Sub(t.Bumped) > max
}
