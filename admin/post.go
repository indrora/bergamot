package admin

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"

	"github.com/indrora/bergamot/authz"
	"github.com/indrora/bergamot/config"
	"github.com/indrora/bergamot/store"
)

// loadPost resolves :board/:id into the post and its thread.
func (a *Admin) loadPost(c fiber.Ctx) (*config.Board, *store.Post, *store.Thread, error) {
	b, ok := a.Cfg.Get().Board(c.Params("board"))
	if !ok {
		return nil, nil, nil, fiber.ErrNotFound
	}
	id, err := strconv.ParseUint(c.Params("id"), 10, 64)
	if err != nil {
		return nil, nil, nil, fiber.ErrNotFound
	}
	p, err := a.Store.GetPost(b.Name, id)
	if err != nil {
		return nil, nil, nil, fiber.ErrNotFound
	}
	t, err := a.Store.GetThread(b.Name, p.Thread)
	if err != nil {
		return nil, nil, nil, fiber.ErrNotFound
	}
	return b, p, t, nil
}

func (a *Admin) handlePost(c fiber.Ctx) error {
	b, p, t, err := a.loadPost(c)
	if err != nil {
		return err
	}
	if err := a.allow(c, b.Name, authz.ObjBoard, authz.ActView); err != nil {
		return err
	}
	var ban *store.Ban
	if bn, err := a.Store.FindBan(p.IP, time.Now()); err == nil {
		ban = bn
	}
	data := a.base(c)
	data["Title"] = fmt.Sprintf("Admin: /%s/ No.%d", b.Name, p.ID)
	data["Board"] = b
	data["Post"] = p
	data["Thread"] = t
	data["IsOP"] = p.ID == t.ID
	data["Ban"] = ban
	data["View"] = a.PostView(p, t)
	data["ThreadHref"] = fmt.Sprintf("/%s/thread/%d#p%d", b.Name, t.ID, p.ID)
	data["MaxAge"] = ""
	if t.MaxAge > 0 {
		data["MaxAge"] = t.MaxAge.String()
	}
	return c.Render("admin/post", data)
}

// PostView renders a post with mod fields for the admin pages.
func (a *Admin) PostView(p *store.Post, t *store.Thread) any {
	return a.Server.PostViewForMod(p, t)
}

// handleAction is the single moderation endpoint. The "action" form field
// picks the operation; the post page and the inline tools on the public
// board/thread pages both post here.
func (a *Admin) handleAction(c fiber.Ctx) error {
	b, p, t, err := a.loadPost(c)
	if err != nil {
		return err
	}
	modName := a.modName(c)
	action := c.FormValue("action")
	if action == "" {
		return fiber.NewError(fiber.StatusBadRequest, "no action")
	}
	// The action name is the casbin action, so each one is a permission.
	if err := a.allow(c, b.Name, authz.ObjPost, action); err != nil {
		return err
	}
	reason := strings.TrimSpace(c.FormValue("reason"))
	self := fmt.Sprintf("/post/%s/%d", b.Name, p.ID)
	boardPage := "/board/" + b.Name
	now := time.Now()

	// Inline tools on the board pages pass "back" so the action returns
	// there. Only same-site paths are honoured; "//host" would be open.
	back := c.FormValue("back")
	if !strings.HasPrefix(back, "/") || strings.HasPrefix(back, "//") {
		back = ""
	}
	finish := func(path, msg string) error {
		if back != "" {
			return c.Redirect().Status(fiber.StatusSeeOther).To(back)
		}
		return a.redirectMsg(c, path, msg)
	}
	// stamp builds the HiddenReason audit string.
	stamp := func(what string) string {
		s := what + " by " + modName + " " + now.UTC().Format(time.RFC3339)
		if reason != "" {
			s += ": " + reason
		}
		return s
	}
	logf := func(what string) {
		a.Log.Infow("mod action", "mod", modName, "action", what, "board", b.Name, "post", p.ID, "reason", reason)
	}

	switch action {
	case "hide":
		p.Hidden, p.HiddenReason, p.HiddenAt = true, stamp("hidden"), now
		if err := a.Store.PutPost(p); err != nil {
			return err
		}
	case "unhide":
		p.Hidden, p.HiddenReason, p.HiddenAt = false, "", time.Time{}
		if err := a.Store.PutPost(p); err != nil {
			return err
		}
	case "delete":
		if p.ID == t.ID {
			return fiber.NewError(fiber.StatusBadRequest, "use thread-delete for an OP")
		}
		up, err := a.Store.DeletePost(b.Name, p.ID)
		if err != nil {
			return err
		}
		_ = a.Uploads.Remove(up)
		logf(action)
		return finish(fmt.Sprintf("/post/%s/%d", b.Name, t.ID), "Post deleted.")
	case "thread-hide":
		t.Hidden, t.HiddenReason, t.HiddenAt = true, stamp("hidden"), now
		if err := a.Store.PutThread(t); err != nil {
			return err
		}
	case "thread-unhide":
		t.Hidden, t.HiddenReason, t.HiddenAt = false, "", time.Time{}
		if err := a.Store.PutThread(t); err != nil {
			return err
		}
	case "thread-delete":
		ups, err := a.Store.DeleteThread(b.Name, t.ID)
		if err != nil {
			return err
		}
		for _, up := range ups {
			_ = a.Uploads.Remove(up)
		}
		logf(action)
		if strings.Contains(back, "/thread/") {
			back = "/" + b.Name + "/" // the thread page no longer exists
		}
		return finish(boardPage, "Thread deleted.")
	case "sticky", "unsticky":
		t.Sticky = action == "sticky"
		if err := a.Store.PutThread(t); err != nil {
			return err
		}
	case "lock", "unlock":
		t.Locked = action == "lock"
		if err := a.Store.PutThread(t); err != nil {
			return err
		}
	case "maxage":
		d, err := parseOptionalDuration(strings.TrimSpace(c.FormValue("maxage")))
		if err != nil {
			return fiber.NewError(fiber.StatusBadRequest, "bad duration; use e.g. 72h or 30m")
		}
		t.MaxAge = d
		if err := a.Store.PutThread(t); err != nil {
			return err
		}
	case "ban":
		target := p.IP
		// An optional prefix length widens the ban to the poster's range.
		if v := strings.TrimSpace(c.FormValue("prefix")); v != "" {
			bits, err := strconv.Atoi(v)
			if err != nil || bits < 0 || bits > 128 {
				return fiber.NewError(fiber.StatusBadRequest, "bad prefix length")
			}
			target, err = store.NormalizeBanTarget(fmt.Sprintf("%s/%d", p.IP, bits))
			if err != nil {
				return fiber.NewError(fiber.StatusBadRequest, err.Error())
			}
		}
		ban := &store.Ban{IP: target, Reason: reason, By: modName, Created: now}
		d, err := parseOptionalDuration(strings.TrimSpace(c.FormValue("duration")))
		if err != nil {
			return err
		}
		if d > 0 {
			ban.Expires = now.Add(d)
		}
		if err := a.Store.PutBan(ban); err != nil {
			return err
		}
	case "unban":
		// Lift whichever entry covers this poster, range or exact.
		target := p.IP
		if bn, err := a.Store.FindBan(p.IP, now); err == nil {
			target = bn.IP
		}
		if err := a.Store.DeleteBan(target); err != nil {
			return err
		}
	case "blockhash":
		if p.Upload == nil {
			return fiber.NewError(fiber.StatusBadRequest, "post has no upload")
		}
		if err := a.Store.PutHashBlock(&store.HashBlock{Hash: p.Upload.Hash, Reason: reason, By: modName, Created: now}); err != nil {
			return err
		}
	default:
		return fiber.NewError(fiber.StatusBadRequest, "unknown action")
	}
	logf(action)
	return finish(self, "Done: "+action)
}
