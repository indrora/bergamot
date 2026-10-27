// Package admin serves the moderator interface. It can be mounted on the
// public app or run on its own listener.
package admin

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/recover"
	"github.com/gofiber/template/html/v2"
	"golang.org/x/crypto/bcrypt"

	"github.com/indrora/bergamot/auth"
	"github.com/indrora/bergamot/config"
	"github.com/indrora/bergamot/server"
	"github.com/indrora/bergamot/store"
)

// Admin wraps the shared server state with admin-specific settings.
type Admin struct {
	*server.Server
	// Base is this app's URL prefix as seen by the browser ("/admin" when
	// mounted, "" when standalone). Used to build links.
	Base string
}

// NewApp builds the admin Fiber application.
func (a *Admin) NewApp(engine *html.Engine, static []fiber.Handler) *fiber.App {
	app := fiber.New(fiber.Config{
		Views:                 engine,
		ViewsLayout:           "layouts/main",
		BodyLimit:             1 << 20,
		DisableStartupMessage: true,
		ErrorHandler:          a.errorHandler,
		ReadTimeout:           60 * time.Second,
		WriteTimeout:          60 * time.Second,
		ServerHeader:          "bergamot",
	})
	app.Use(recover.New())
	for _, h := range static {
		app.Use("/static", h)
	}
	app.Get("/login", a.handleLoginForm)
	app.Post("/login", a.handleLogin)
	app.Get("/logout", a.handleLogout)

	app.Use(a.requireMod)
	app.Get("/", a.handleDashboard)
	app.Get("/board/:board", a.handleBoard)
	app.Get("/post/:board/:id", a.handlePost)
	app.Post("/post/:board/:id", a.handleAction)
	app.Get("/bans", a.handleBans)
	app.Post("/bans", a.handleBanAdd)
	app.Post("/bans/remove", a.handleBanRemove)
	app.Get("/hashes", a.handleHashes)
	app.Post("/hashes", a.handleHashAdd)
	app.Post("/hashes/remove", a.handleHashRemove)
	app.Get("/config", a.handleConfigForm)
	app.Post("/config", a.handleConfigSave)
	return app
}

// --- plumbing --------------------------------------------------------------

func (a *Admin) url(path string) string { return a.Base + path }

func (a *Admin) base(c *fiber.Ctx) fiber.Map {
	cfg := a.Cfg.Get()
	m := fiber.Map{
		"SiteName":  cfg.SiteName,
		"Boards":    cfg.Boards,
		"AdminBase": a.Base,
		"StaticVer": server.StaticVersion,
		"Mod":       "",
		"Title":     "Admin",
		"BodyClass": "admin",
		"Base":      a.Base,
		"CSRF":      auth.CSRF(cfg.Secret, c.Cookies(auth.CookieName)),
		"Flash":     c.Query("msg"),
	}
	if mod, ok := a.Mod(c); ok {
		m["Mod"] = mod.Name
	}
	return m
}

func (a *Admin) requireMod(c *fiber.Ctx) error {
	if _, ok := a.Mod(c); !ok {
		return c.Redirect(a.url("/login"), fiber.StatusSeeOther)
	}
	if c.Method() == fiber.MethodPost {
		if !auth.CheckCSRF(a.Cfg.Get().Secret, c.Cookies(auth.CookieName), c.FormValue("csrf")) {
			return fiber.NewError(fiber.StatusForbidden, "bad CSRF token")
		}
	}
	return c.Next()
}

func (a *Admin) errorHandler(c *fiber.Ctx, err error) error {
	status := fiber.StatusInternalServerError
	msg := "Something went wrong."
	if fe, ok := err.(*fiber.Error); ok {
		status = fe.Code
		if status < 500 {
			msg = fe.Message
		}
	} else if err == store.ErrNotFound {
		status, msg = fiber.StatusNotFound, "Not found."
	}
	if status >= 500 {
		a.Log.Error("admin request failed", "path", c.Path(), "err", err)
	}
	c.Status(status)
	data := a.base(c)
	data["Title"] = strconv.Itoa(status)
	data["Message"] = msg
	data["Back"] = a.url("/")
	if rerr := c.Render("error", data); rerr != nil {
		return c.SendString(msg)
	}
	return nil
}

// redirectMsg sends the user to path with a flash message.
func (a *Admin) redirectMsg(c *fiber.Ctx, path, msg string) error {
	if msg != "" {
		path += "?msg=" + url.QueryEscape(msg)
	}
	return c.Redirect(a.url(path), fiber.StatusSeeOther)
}

// --- auth ------------------------------------------------------------------

func (a *Admin) handleLoginForm(c *fiber.Ctx) error {
	data := a.base(c)
	data["Title"] = "Login"
	data["Error"] = c.Query("err")
	return c.Render("admin/login", data)
}

func (a *Admin) handleLogin(c *fiber.Ctx) error {
	cfg := a.Cfg.Get()
	name := strings.TrimSpace(c.FormValue("name"))
	pass := c.FormValue("password")
	mod, ok := cfg.Moderator(name)
	// Always run a bcrypt compare so timing doesn't reveal valid names.
	hash := "$2a$10$7EqJtq98hPqEX7fNZaFWoOhi5XKzh3CZ4tE.fS5iwvUSOvvHLvNXW" // "nope"
	if ok {
		hash = mod.PasswordHash
	}
	if err := bcrypt.CompareHashAndPassword([]byte(hash), []byte(pass)); err != nil || !ok {
		a.Log.Warn("admin login failed", "name", name, "ip", server.ClientIP(c, cfg))
		return c.Redirect(a.url("/login?err=1"), fiber.StatusSeeOther)
	}
	c.Cookie(&fiber.Cookie{
		Name:     auth.CookieName,
		Value:    auth.Sign(cfg.Secret, mod.Name, time.Now()),
		Path:     "/",
		HTTPOnly: true,
		SameSite: "Lax",
		Expires:  time.Now().Add(auth.SessionTTL),
	})
	a.Log.Info("admin login", "name", name, "ip", server.ClientIP(c, cfg))
	return c.Redirect(a.url("/"), fiber.StatusSeeOther)
}

func (a *Admin) handleLogout(c *fiber.Ctx) error {
	c.Cookie(&fiber.Cookie{Name: auth.CookieName, Value: "", Path: "/", Expires: time.Unix(0, 0), HTTPOnly: true})
	return c.Redirect(a.url("/login"), fiber.StatusSeeOther)
}

// --- pages -----------------------------------------------------------------

type boardStat struct {
	Board   config.Board
	Visible int
	Hidden  int
}

func (a *Admin) handleDashboard(c *fiber.Ctx) error {
	cfg := a.Cfg.Get()
	var stats []boardStat
	for _, b := range cfg.Boards {
		ts, err := a.Store.ListThreads(b.Name, true)
		if err != nil {
			return err
		}
		st := boardStat{Board: b}
		for _, t := range ts {
			if t.Hidden {
				st.Hidden++
			} else {
				st.Visible++
			}
		}
		stats = append(stats, st)
	}
	bans, _ := a.Store.ListBans()
	hashes, _ := a.Store.ListHashBlocks()
	data := a.base(c)
	data["Stats"] = stats
	data["BanCount"] = len(bans)
	data["HashCount"] = len(hashes)
	return c.Render("admin/dashboard", data)
}

type threadRow struct {
	*store.Thread
	Subject string
	Href    string
	ModHref string
	Expired bool
}

func (a *Admin) handleBoard(c *fiber.Ctx) error {
	b, ok := a.Cfg.Get().Board(c.Params("board"))
	if !ok {
		return fiber.ErrNotFound
	}
	ts, err := a.Store.ListThreads(b.Name, true)
	if err != nil {
		return err
	}
	rows := make([]threadRow, 0, len(ts))
	for _, t := range ts {
		row := threadRow{
			Thread:  t,
			Href:    fmt.Sprintf("/%s/thread/%d", b.Name, t.ID),
			ModHref: a.url(fmt.Sprintf("/post/%s/%d", b.Name, t.ID)),
		}
		if op, err := a.Store.GetPost(b.Name, t.ID); err == nil {
			row.Subject = op.Subject
			if row.Subject == "" {
				row.Subject = snippet(op.Body, 60)
			}
		}
		rows = append(rows, row)
	}
	data := a.base(c)
	data["Title"] = "Admin: /" + b.Name + "/"
	data["Board"] = b
	data["Threads"] = rows
	return c.Render("admin/board", data)
}

func snippet(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	r := []rune(s)
	if len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

// loadPost resolves :board/:id into the post and its thread.
func (a *Admin) loadPost(c *fiber.Ctx) (*config.Board, *store.Post, *store.Thread, error) {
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

func (a *Admin) handlePost(c *fiber.Ctx) error {
	b, p, t, err := a.loadPost(c)
	if err != nil {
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

func (a *Admin) handleAction(c *fiber.Ctx) error {
	b, p, t, err := a.loadPost(c)
	if err != nil {
		return err
	}
	mod, _ := a.Mod(c)
	modName := ""
	if mod != nil {
		modName = mod.Name
	}
	action := c.FormValue("action")
	reason := strings.TrimSpace(c.FormValue("reason"))
	self := fmt.Sprintf("/post/%s/%d", b.Name, p.ID)
	boardPage := "/board/" + b.Name
	now := time.Now()
	// Inline tools on the board pages pass "back" so the action returns
	// there. Only same-site paths are honoured.
	back := c.FormValue("back")
	if !strings.HasPrefix(back, "/") || strings.HasPrefix(back, "//") {
		back = ""
	}
	finish := func(path, msg string) error {
		if back != "" {
			return c.Redirect(back, fiber.StatusSeeOther)
		}
		return a.redirectMsg(c, path, msg)
	}
	stamp := func(what string) string {
		s := what + " by " + modName + " " + now.UTC().Format(time.RFC3339)
		if reason != "" {
			s += ": " + reason
		}
		return s
	}
	logf := func(what string) {
		a.Log.Info("mod action", "mod", modName, "action", what, "board", b.Name, "post", p.ID, "reason", reason)
	}

	switch action {
	case "hide":
		p.Hidden, p.HiddenReason = true, stamp("hidden")
		if err := a.Store.PutPost(p); err != nil {
			return err
		}
	case "unhide":
		p.Hidden, p.HiddenReason = false, ""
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
		t.Hidden, t.HiddenReason = true, stamp("hidden")
		if err := a.Store.PutThread(t); err != nil {
			return err
		}
	case "thread-unhide":
		t.Hidden, t.HiddenReason = false, ""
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
		v := strings.TrimSpace(c.FormValue("maxage"))
		if v == "" || v == "0" {
			t.MaxAge = 0
		} else {
			d, err := time.ParseDuration(v)
			if err != nil || d < 0 {
				return fiber.NewError(fiber.StatusBadRequest, "bad duration; use e.g. 72h or 30m")
			}
			t.MaxAge = d
		}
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
		if v := strings.TrimSpace(c.FormValue("duration")); v != "" && v != "0" {
			d, err := time.ParseDuration(v)
			if err != nil || d <= 0 {
				return fiber.NewError(fiber.StatusBadRequest, "bad duration; use e.g. 24h")
			}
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

// --- bans ------------------------------------------------------------------

func (a *Admin) handleBans(c *fiber.Ctx) error {
	bans, err := a.Store.ListBans()
	if err != nil {
		return err
	}
	data := a.base(c)
	data["Title"] = "Admin: bans"
	data["Bans"] = bans
	data["Now"] = time.Now()
	return c.Render("admin/bans", data)
}

func (a *Admin) handleBanAdd(c *fiber.Ctx) error {
	mod, _ := a.Mod(c)
	ip := strings.TrimSpace(c.FormValue("ip"))
	if ip == "" {
		return fiber.NewError(fiber.StatusBadRequest, "ip is required")
	}
	ban := &store.Ban{IP: ip, Reason: strings.TrimSpace(c.FormValue("reason")), By: mod.Name, Created: time.Now()}
	if v := strings.TrimSpace(c.FormValue("duration")); v != "" && v != "0" {
		d, err := time.ParseDuration(v)
		if err != nil || d <= 0 {
			return fiber.NewError(fiber.StatusBadRequest, "bad duration; use e.g. 24h")
		}
		ban.Expires = ban.Created.Add(d)
	}
	if err := a.Store.PutBan(ban); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, err.Error())
	}
	ip = ban.IP // normalised
	a.Log.Info("mod action", "mod", mod.Name, "action", "ban", "ip", ip)
	return a.redirectMsg(c, "/bans", "Banned "+ip)
}

func (a *Admin) handleBanRemove(c *fiber.Ctx) error {
	mod, _ := a.Mod(c)
	ip := strings.TrimSpace(c.FormValue("ip"))
	if err := a.Store.DeleteBan(ip); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, err.Error())
	}
	a.Log.Info("mod action", "mod", mod.Name, "action", "unban", "ip", ip)
	return a.redirectMsg(c, "/bans", "Unbanned "+ip)
}

// --- hash blocklist --------------------------------------------------------

func (a *Admin) handleHashes(c *fiber.Ctx) error {
	hs, err := a.Store.ListHashBlocks()
	if err != nil {
		return err
	}
	data := a.base(c)
	data["Title"] = "Admin: blocked hashes"
	data["Hashes"] = hs
	return c.Render("admin/hashes", data)
}

func (a *Admin) handleHashAdd(c *fiber.Ctx) error {
	mod, _ := a.Mod(c)
	h := strings.ToLower(strings.TrimSpace(c.FormValue("hash")))
	hb := &store.HashBlock{Hash: h, Reason: strings.TrimSpace(c.FormValue("reason")), By: mod.Name, Created: time.Now()}
	if err := a.Store.PutHashBlock(hb); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, err.Error())
	}
	a.Log.Info("mod action", "mod", mod.Name, "action", "blockhash", "hash", h)
	return a.redirectMsg(c, "/hashes", "Blocked.")
}

func (a *Admin) handleHashRemove(c *fiber.Ctx) error {
	mod, _ := a.Mod(c)
	h := strings.ToLower(strings.TrimSpace(c.FormValue("hash")))
	if err := a.Store.DeleteHashBlock(h); err != nil {
		return err
	}
	a.Log.Info("mod action", "mod", mod.Name, "action", "unblockhash", "hash", h)
	return a.redirectMsg(c, "/hashes", "Unblocked.")
}

// --- config ----------------------------------------------------------------

func (a *Admin) handleConfigForm(c *fiber.Ctx) error {
	data := a.base(c)
	data["Title"] = "Admin: config"
	data["Config"] = string(a.Cfg.Raw())
	data["Path"] = a.Cfg.Path()
	data["Error"] = c.Query("err")
	return c.Render("admin/config", data)
}

func (a *Admin) handleConfigSave(c *fiber.Ctx) error {
	mod, _ := a.Mod(c)
	raw := strings.ReplaceAll(c.FormValue("config"), "\r\n", "\n")
	if err := a.Cfg.Save([]byte(raw)); err != nil {
		a.Log.Warn("config save rejected", "mod", mod.Name, "err", err)
		return c.Redirect(a.url("/config?err="+url.QueryEscape(err.Error())), fiber.StatusSeeOther)
	}
	a.Log.Info("config saved", "mod", mod.Name)
	return a.redirectMsg(c, "/config", "Saved and reloaded.")
}
