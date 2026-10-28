package server

import (
	"errors"
	"fmt"
	"mime"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gofiber/fiber/v3"

	"github.com/indrora/bergamot/authz"
	"github.com/indrora/bergamot/config"
	"github.com/indrora/bergamot/store"
	"github.com/indrora/bergamot/ui"
	"github.com/indrora/bergamot/upload"
)

// handleIndex lists the boards.
func (s *Server) handleIndex(c fiber.Ctx) error {
	if WantsJSON(c) {
		cfg := s.Cfg.Get()
		boards := make([]*JSONBoard, 0, len(cfg.Boards))
		for i := range cfg.Boards {
			boards = append(boards, jsonBoard(&cfg.Boards[i]))
		}
		return c.JSON(fiber.Map{"site": cfg.SiteName, "boards": boards})
	}
	return c.Render("index", s.base(c))
}

// board resolves the :board param or 404s.
func (s *Server) board(c fiber.Ctx) (*config.Board, error) {
	b, ok := s.Cfg.Get().Board(c.Params("board"))
	if !ok {
		return nil, fail(fiber.StatusNotFound, "No such board.")
	}
	return b, nil
}

// handleBoard renders one page of a board.
func (s *Server) handleBoard(c fiber.Ctx) error {
	b, err := s.board(c)
	if err != nil {
		return err
	}
	page := 1
	if p := c.Params("page"); p != "" {
		page, err = strconv.Atoi(p)
		if err != nil || page < 1 || page > b.Pages {
			return fail(fiber.StatusNotFound, "No such page.")
		}
	}
	s.Count(b.Name, MetricViews)
	mc := s.modContext(c, b.Name)
	mod := mc.Mod
	threads, err := s.Store.ListThreads(b.Name, false)
	if err != nil {
		return err
	}
	// Cap at the board's page limit so culled-but-not-yet-pruned threads
	// don't show up past the last page.
	if max := b.Pages * b.ThreadsPerPage; len(threads) > max {
		threads = threads[:max]
	}
	total := len(threads)
	start := (page - 1) * b.ThreadsPerPage
	if start > total {
		start = total
	}
	end := start + b.ThreadsPerPage
	if end > total {
		end = total
	}
	if WantsJSON(c) {
		out := make([]*JSONThread, 0, end-start)
		for _, t := range threads[start:end] {
			posts, err := s.Store.ListPosts(b.Name, t.ID, false)
			if err != nil {
				return err
			}
			if len(posts) == 0 {
				continue
			}
			omitted := 0
			if replies := len(posts) - 1; replies > b.RepliesShown {
				omitted = replies - b.RepliesShown
				posts = append(posts[:1:1], posts[len(posts)-b.RepliesShown:]...)
			}
			jt := s.jsonThread(t, posts, s.resolver(b.Name, 0), mod)
			jt.Omitted = omitted
			out = append(out, jt)
		}
		pages := (total + b.ThreadsPerPage - 1) / b.ThreadsPerPage
		if pages < 1 {
			pages = 1
		}
		return c.JSON(fiber.Map{
			"board":   jsonBoard(b),
			"page":    page,
			"pages":   pages,
			"threads": out,
		})
	}
	views := make([]*ThreadView, 0, end-start)
	for _, t := range threads[start:end] {
		posts, err := s.Store.ListPosts(b.Name, t.ID, false)
		if err != nil {
			return err
		}
		if len(posts) == 0 {
			continue
		}
		resolve := s.resolver(b.Name, 0)
		tv := &ThreadView{OP: s.postView(posts[0], t, resolve, mc)}
		replies := posts[1:]
		if len(replies) > b.RepliesShown {
			tv.Omitted = len(replies) - b.RepliesShown
			replies = replies[len(replies)-b.RepliesShown:]
		}
		for _, p := range replies {
			tv.Replies = append(tv.Replies, s.postView(p, nil, resolve, mc))
		}
		views = append(views, tv)
	}
	data := s.base(c)
	data["Title"] = "/" + b.Name + "/ - " + b.Title
	data["Board"] = b
	data["BoardCSS"] = b.CSSHref()
	data["Thread"] = nil
	data["Threads"] = views
	data["Pages"] = pager(b, total, page)
	data["MaxUpload"] = s.Cfg.Get().Uploads.MaxSize
	return c.Render("board", data)
}

// handleThread renders a full thread.
func (s *Server) handleThread(c fiber.Ctx) error {
	b, err := s.board(c)
	if err != nil {
		return err
	}
	id, err := strconv.ParseUint(c.Params("id"), 10, 64)
	if err != nil {
		return fail(fiber.StatusNotFound, "No such thread.")
	}
	mc := s.modContext(c, b.Name)
	mod := mc.Mod
	t, err := s.Store.GetThread(b.Name, id)
	if err != nil {
		// Allow /b/thread/<reply id> to redirect to the owning thread.
		if tid, lerr := s.Store.ThreadOf(b.Name, id); lerr == nil && tid != id {
			return c.Redirect().Status(fiber.StatusMovedPermanently).To(fmt.Sprintf("%s#p%d", threadHref(b.Name, tid), id))
		}
		return fail(fiber.StatusNotFound, "No such thread.")
	}
	if t.Hidden && !mod {
		return fail(fiber.StatusNotFound, "No such thread.")
	}
	s.Count(b.Name, MetricViews)
	posts, err := s.Store.ListPosts(b.Name, t.ID, mod)
	if err != nil {
		return err
	}
	if len(posts) == 0 {
		return fail(fiber.StatusNotFound, "No such thread.")
	}
	resolve := s.resolver(b.Name, t.ID)
	if WantsJSON(c) {
		return c.JSON(fiber.Map{
			"board":  jsonBoard(b),
			"thread": s.jsonThread(t, posts, resolve, mod),
		})
	}
	data := s.base(c)
	data["Title"] = subjectOr(posts[0], fmt.Sprintf("Thread No.%d", t.ID))
	data["Board"] = b
	data["BoardCSS"] = b.CSSHref()
	data["Thread"] = t
	data["OP"] = s.postView(posts[0], t, resolve, mc)
	replies := make([]*PostView, 0, len(posts)-1)
	for _, p := range posts[1:] {
		replies = append(replies, s.postView(p, nil, resolve, mc))
	}
	data["Replies"] = replies
	data["MaxUpload"] = s.Cfg.Get().Uploads.MaxSize
	return c.Render("thread", data)
}

func subjectOr(p *store.Post, alt string) string {
	if p != nil && p.Subject != "" {
		return p.Subject
	}
	return alt
}

// handleUpload serves a stored file. The URL is /uploads/<uuid>/<name> and
// <name> must equal the filename stored with the post; anything else 404s,
// so a link cannot relabel someone else's file.
func (s *Server) handleUpload(c fiber.Ctx) error {
	id := c.Params("uuid")
	if len(id) != 36 {
		return fail(fiber.StatusNotFound, "Not found.")
	}
	u, err := s.Store.GetUpload(id)
	if err != nil {
		return fail(fiber.StatusNotFound, "Not found.")
	}
	// Fiber hands the segment over still percent-encoded.
	name, err := url.PathUnescape(c.Params("name"))
	if err != nil || name != u.Name {
		return fail(fiber.StatusNotFound, "Not found.")
	}
	// Hidden posts keep their files but stop serving them to the public.
	if _, mod := s.Mod(c); !mod {
		p, err := s.Store.GetPost(u.Board, u.Post)
		if err != nil || p.Hidden {
			return fail(fiber.StatusNotFound, "Not found.")
		}
		if t, err := s.Store.GetThread(u.Board, p.Thread); err != nil || t.Hidden {
			return fail(fiber.StatusNotFound, "Not found.")
		}
	}
	disp := "inline"
	// Anything a browser might execute is forced to download.
	if !strings.HasPrefix(u.MIME, "image/") && !strings.HasPrefix(u.MIME, "video/") &&
		!strings.HasPrefix(u.MIME, "audio/") && u.MIME != "application/pdf" && u.MIME != "text/plain" {
		disp = "attachment"
	}
	c.Set("Content-Type", u.MIME)
	c.Set("Content-Disposition", mime.FormatMediaType(disp, map[string]string{"filename": u.Name}))
	c.Set("X-Content-Type-Options", "nosniff")
	c.Set("Cache-Control", "public, max-age=86400")
	return c.SendFile(s.Uploads.Path(u), fiber.SendFile{Compress: false, ByteRange: true})
}

// --- posting ---------------------------------------------------------------

// parseOptions splits the email/options field into flags.
func parseOptions(field string) (sage, capcode bool) {
	for _, tok := range strings.FieldsFunc(strings.ToLower(field), func(r rune) bool {
		return r == ' ' || r == ',' || r == ';'
	}) {
		switch tok {
		case "sage":
			sage = true
		case "capcode", "mod":
			capcode = true
		}
	}
	return
}

// handlePost creates a thread or a reply.
func (s *Server) handlePost(c fiber.Ctx) error {
	b, err := s.board(c)
	if err != nil {
		return err
	}
	cfg := s.Cfg.Get()
	back := "/" + b.Name + "/"
	now := time.Now()
	ip := ClientIP(c, cfg)

	// Bans first, before any work is done. Covers single IPs and ranges.
	if ban, err := s.Store.FindBan(ip, now); err == nil {
		msg := "You are banned."
		if ban.Reason != "" {
			msg += " Reason: " + ban.Reason
		}
		if !ban.Expires.IsZero() {
			msg += " Expires: " + ban.Expires.UTC().Format("2006-01-02 15:04")
		}
		return failBack(fiber.StatusForbidden, msg, back)
	}

	var thread *store.Thread
	if tv := strings.TrimSpace(c.FormValue("thread")); tv != "" {
		tid, err := strconv.ParseUint(tv, 10, 64)
		if err != nil {
			return failBack(fiber.StatusBadRequest, "Bad thread id.", back)
		}
		thread, err = s.Store.GetThread(b.Name, tid)
		if err != nil || thread.Hidden {
			return failBack(fiber.StatusNotFound, "That thread does not exist.", back)
		}
		back = threadHref(b.Name, tid)
		if thread.Locked {
			return failBack(fiber.StatusForbidden, "That thread is locked.", back)
		}
	}

	name, trip := ui.ParseName(c.FormValue("name"), cfg.Secret)
	name = clip(name, 80)
	subject := clip(strings.TrimSpace(c.FormValue("subject")), 120)
	body := strings.TrimSpace(strings.ReplaceAll(c.FormValue("body"), "\r\n", "\n"))
	if utf8.RuneCountInString(body) > b.MaxBody {
		return failBack(fiber.StatusBadRequest, fmt.Sprintf("Comment is too long (max %d characters).", b.MaxBody), back)
	}
	sage, wantCap := parseOptions(c.FormValue("email"))
	capcode := ""
	if wantCap && s.Can(c, b.Name, authz.ObjPost, "capcode") {
		// Can already proved there is a moderator; a capcode only applies
		// on boards they moderate.
		mod, _ := s.Mod(c)
		capcode = mod.Capcode
		if capcode == "" {
			capcode = "Mod"
		}
	}

	// Upload, if any.
	var up *store.Upload
	fh, ferr := c.FormFile("file")
	if ferr == nil && fh != nil && fh.Size > 0 {
		up, err = s.Uploads.Process(&cfg.Uploads, b, fh)
		if err != nil {
			var rej *upload.Rejected
			if errors.As(err, &rej) {
				return failBack(fiber.StatusBadRequest, "Upload rejected: "+rej.Reason, back)
			}
			return err
		}
	}
	// From here on, a failure must remove the stored file.
	keep := false
	defer func() {
		if !keep && up != nil {
			_ = s.Uploads.Remove(up)
		}
	}()

	if body == "" && up == nil {
		return failBack(fiber.StatusBadRequest, "A comment or a file is required.", back)
	}
	if thread == nil && up == nil && b.RequireFileForThread {
		return failBack(fiber.StatusBadRequest, "A file is required to start a thread.", back)
	}

	id, err := s.Store.NextID(b.Name)
	if err != nil {
		return err
	}
	post := &store.Post{
		ID:      id,
		Board:   b.Name,
		Name:    name,
		Trip:    trip,
		Capcode: capcode,
		Subject: subject,
		Body:    body,
		Sage:    sage,
		Created: now,
		IP:      ip,
		IPHash:  HashIP(cfg.Secret, ip),
		Session: SessionID(c),
		Upload:  up,
	}
	if up != nil {
		up.Board = b.Name
		up.Post = id
	}
	_ = s.Store.TouchSession(post.Session, now)

	if thread == nil {
		post.Thread = id
		t := &store.Thread{ID: id, Board: b.Name, Created: now, Bumped: now}
		if err := s.Store.CreateThread(t, post); err != nil {
			return err
		}
		keep = true
		s.Count(b.Name, MetricThreads)
		s.Log.Infow("new thread", "board", b.Name, "id", id, "ip", ip)
		if WantsJSON(c) {
			return c.Status(fiber.StatusCreated).JSON(fiber.Map{
				"id": id, "thread": id, "board": b.Name, "url": threadHref(b.Name, id),
			})
		}
		return c.Redirect().Status(fiber.StatusSeeOther).To(threadHref(b.Name, id))
	}

	post.Thread = thread.ID
	bump := !sage && thread.Replies < b.BumpLimit
	if err := s.Store.AddReply(post, bump); err != nil {
		return err
	}
	keep = true
	s.Count(b.Name, MetricReplies)
	s.Log.Infow("new reply", "board", b.Name, "thread", thread.ID, "id", id, "ip", ip)
	if WantsJSON(c) {
		return c.Status(fiber.StatusCreated).JSON(fiber.Map{
			"id": id, "thread": thread.ID, "board": b.Name,
			"url": fmt.Sprintf("%s#p%d", threadHref(b.Name, thread.ID), id),
		})
	}
	return c.Redirect().Status(fiber.StatusSeeOther).To(fmt.Sprintf("%s#p%d", threadHref(b.Name, thread.ID), id))
}

func clip(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n])
}
