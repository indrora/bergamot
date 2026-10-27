package admin

import (
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"
	"golang.org/x/crypto/bcrypt"

	"github.com/indrora/bergamot/auth"
	"github.com/indrora/bergamot/server"
)

// dummyHash is a bcrypt hash of a throwaway password. Login always runs a
// compare against something so the response time doesn't reveal whether
// the moderator name exists.
const dummyHash = "$2a$10$7EqJtq98hPqEX7fNZaFWoOhi5XKzh3CZ4tE.fS5iwvUSOvvHLvNXW" // "nope"

func (a *Admin) handleLoginForm(c fiber.Ctx) error {
	data := a.base(c)
	data["Title"] = "Login"
	data["Error"] = c.Query("err")
	return c.Render("admin/login", data)
}

func (a *Admin) handleLogin(c fiber.Ctx) error {
	cfg := a.Cfg.Get()
	name := strings.TrimSpace(c.FormValue("name"))
	pass := c.FormValue("password")
	mod, ok := cfg.Moderator(name)
	hash := dummyHash
	if ok {
		hash = mod.PasswordHash
	}
	if err := bcrypt.CompareHashAndPassword([]byte(hash), []byte(pass)); err != nil || !ok {
		a.Log.Warnw("admin login failed", "name", name, "ip", server.ClientIP(c, cfg))
		return c.Redirect().Status(fiber.StatusSeeOther).To(a.url("/login?err=1"))
	}
	c.Cookie(&fiber.Cookie{
		Name:     auth.CookieName,
		Value:    auth.Sign(cfg.Secret, mod.Name, time.Now()),
		Path:     "/",
		HTTPOnly: true,
		SameSite: "Lax",
		Expires:  time.Now().Add(auth.SessionTTL),
	})
	a.Log.Infow("admin login", "name", name, "ip", server.ClientIP(c, cfg))
	return c.Redirect().Status(fiber.StatusSeeOther).To(a.url("/"))
}

func (a *Admin) handleLogout(c fiber.Ctx) error {
	c.Cookie(&fiber.Cookie{Name: auth.CookieName, Value: "", Path: "/", Expires: time.Unix(0, 0), HTTPOnly: true})
	return c.Redirect().Status(fiber.StatusSeeOther).To(a.url("/login"))
}
