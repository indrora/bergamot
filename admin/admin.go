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

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/recover"
	"github.com/gofiber/template/html/v3"

	"github.com/indrora/bergamot/auth"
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
	app.Get("/stats", a.handleStats)
	return app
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
	}
	if mod, ok := a.Mod(c); ok {
		m["Mod"] = mod.Name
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
