// Package admin serves the moderator interface. It can be mounted on the
// public app or run on its own listener.
//
// The package is split by duty:
//
//	admin.go   - Admin type, app construction, routing, shared plumbing
//	auth.go    - login / logout
//	pages.go   - dashboard and per-board thread listing
//	post.go    - single-post view and the moderation action endpoint
//	bans.go    - IP / CIDR ban list
//	hashes.go  - upload hash blocklist
//	config.go  - in-browser config editor
//	staff.go   - moderator logins, roles and board assignments
//	boards.go  - board add / edit / remove
//	stats.go   - activity over time (views, threads, replies)
//
// Request logging and the metrics monitor live on whichever listener the
// admin app is on: the public app provides them when the admin app is
// mounted there (see server.NewApp), and NewApp adds them itself when it
// runs standalone on --admin-bind.
package admin

import (
	"net/url"
	"strconv"
	"time"

	fibercasbin "github.com/gofiber/contrib/v3/casbin/v2"
	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/recover"
	"github.com/gofiber/template/html/v3"

	"github.com/indrora/bergamot/auth"
	"github.com/indrora/bergamot/authz"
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
		Views:        engine,
		ViewsLayout:  "layouts/main",
		BodyLimit:    1 << 20,
		ErrorHandler: a.errorHandler,
		ReadTimeout:  60 * time.Second,
		WriteTimeout: 60 * time.Second,
		ServerHeader: "bergamot",
	})
	if a.Base == "" {
		// Standalone listener: nothing above us provides these.
		app.Use(a.Monitor("/monitor"))
		app.Use(a.RequestLog())
	}
	app.Use(recover.New())
	for _, h := range static {
		app.Use("/static", h)
	}
	// Reachable without a session.
	app.Get("/login", a.handleLoginForm)
	app.Post("/login", a.handleLogin)
	app.Get("/logout", a.handleLogout)

	// Everything below needs a signed mod cookie; POSTs also need CSRF.
	app.Use(a.requireMod)

	// Site-wide pages are admin-only, gated by the casbin middleware with
	// the subject's role as the casbin subject. Board-scoped pages check
	// inside their handlers (see a.allow), since the board is a route
	// parameter and a mod's board list lives in the config.
	rbac := fibercasbin.New(fibercasbin.Config{
		Enforcer: server.Enforcer(),
		Lookup: func(c fiber.Ctx) string {
			if mod, ok := a.Mod(c); ok {
				return mod.Role
			}
			return ""
		},
		Unauthorized: func(c fiber.Ctx) error {
			return c.Redirect().Status(fiber.StatusSeeOther).To(a.url("/login"))
		},
		Forbidden: func(c fiber.Ctx) error { return errForbidden },
	})
	adminOnly := func(obj, act string) fiber.Handler {
		return rbac.RequiresPermissions([]string{obj + ":" + act})
	}

	app.Get("/", a.handleDashboard)
	app.Get("/board/:board", a.handleBoard)
	app.Get("/post/:board/:id", a.handlePost)
	app.Post("/post/:board/:id", a.handleAction)
	app.Get("/stats", a.handleStats)
	app.Get("/bans", adminOnly(authz.ObjBans, authz.ActManage), a.handleBans)
	app.Post("/bans", adminOnly(authz.ObjBans, authz.ActManage), a.handleBanAdd)
	app.Post("/bans/remove", adminOnly(authz.ObjBans, authz.ActManage), a.handleBanRemove)
	app.Get("/hashes", adminOnly(authz.ObjHashes, authz.ActManage), a.handleHashes)
	app.Post("/hashes", adminOnly(authz.ObjHashes, authz.ActManage), a.handleHashAdd)
	app.Post("/hashes/remove", adminOnly(authz.ObjHashes, authz.ActManage), a.handleHashRemove)
	app.Get("/config", adminOnly(authz.ObjConfig, authz.ActManage), a.handleConfigForm)
	app.Post("/config", adminOnly(authz.ObjConfig, authz.ActManage), a.handleConfigSave)
	staff := adminOnly(authz.ObjStaff, authz.ActManage)
	app.Get("/staff", staff, a.handleStaff)
	app.Get("/staff/new", staff, a.handleStaffNew)
	app.Post("/staff/new", staff, a.handleStaffSave)
	app.Get("/staff/:name", staff, a.handleStaffEdit)
	app.Post("/staff/:name", staff, a.handleStaffSave)
	app.Post("/staff/:name/remove", staff, a.handleStaffRemove)
	boards := adminOnly(authz.ObjBoardConfig, authz.ActManage)
	app.Get("/boards", boards, a.handleBoards)
	app.Get("/boards/new", boards, a.handleBoardNew)
	app.Post("/boards/new", boards, a.handleBoardSave)
	app.Get("/boards/:board", boards, a.handleBoardEdit)
	app.Post("/boards/:board", boards, a.handleBoardSave)
	app.Post("/boards/:board/remove", boards, a.handleBoardRemove)
	// The monitor middleware (server.Monitor) answers admins before the
	// request gets here; anyone else lands on this route and gets a 403.
	app.Get("/monitor", adminOnly(authz.ObjMonitor, authz.ActView), func(fiber.Ctx) error { return fiber.ErrNotFound })
	return app
}

// errForbidden is what a moderator sees when the role or board scope
// does not cover what they asked for.
var errForbidden = fiber.NewError(fiber.StatusForbidden, "You do not have permission to do that.")

// allow returns errForbidden unless the request's moderator may do act on
// obj for board (a board name or authz.SiteWide).
func (a *Admin) allow(c fiber.Ctx, board, obj, act string) error {
	if !a.Can(c, board, obj, act) {
		return errForbidden
	}
	return nil
}

// --- plumbing --------------------------------------------------------------

// url prefixes an admin-relative path with the mount base.
func (a *Admin) url(path string) string { return a.Base + path }

// base returns the template data every admin page starts from.
func (a *Admin) base(c fiber.Ctx) fiber.Map {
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
		"IsAdmin":   false,
		"ModBoards": []config.Board(nil), // boards this moderator may act on
	}
	if mod, ok := a.Mod(c); ok {
		m["Mod"] = mod.Name
		m["IsAdmin"] = mod.IsAdmin()
		m["ModBoards"] = a.ModBoards(mod)
	}
	return m
}

// requireMod gates the moderator routes: no valid session cookie redirects
// to the login page, and any POST must carry a matching CSRF token.
func (a *Admin) requireMod(c fiber.Ctx) error {
	if _, ok := a.Mod(c); !ok {
		return c.Redirect().Status(fiber.StatusSeeOther).To(a.url("/login"))
	}
	if c.Method() == fiber.MethodPost {
		if !auth.CheckCSRF(a.Cfg.Get().Secret, c.Cookies(auth.CookieName), c.FormValue("csrf")) {
			return fiber.NewError(fiber.StatusForbidden, "bad CSRF token")
		}
	}
	return c.Next()
}

// modName returns the logged-in moderator's name, or "" when there is none
// (which should not happen behind requireMod, but the handlers stay safe).
func (a *Admin) modName(c fiber.Ctx) string {
	if mod, ok := a.Mod(c); ok && mod != nil {
		return mod.Name
	}
	return ""
}

// errorHandler renders errors through the admin error template, hiding
// internal messages for 5xx and logging them instead.
func (a *Admin) errorHandler(c fiber.Ctx, err error) error {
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
		a.Log.Errorw("admin request failed", "path", c.Path(), "err", err)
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
func (a *Admin) redirectMsg(c fiber.Ctx, path, msg string) error {
	if msg != "" {
		path += "?msg=" + url.QueryEscape(msg)
	}
	return c.Redirect().Status(fiber.StatusSeeOther).To(a.url(path))
}

// parseOptionalDuration reads a form field like "24h". Empty or "0" yields
// zero (meaning "none"); anything unparsable or non-positive is an error.
func parseOptionalDuration(v string) (time.Duration, error) {
	if v == "" || v == "0" {
		return 0, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil || d <= 0 {
		return 0, fiber.NewError(fiber.StatusBadRequest, "bad duration; use e.g. 24h")
	}
	return d, nil
}
