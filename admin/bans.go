package admin

import (
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"

	"github.com/indrora/bergamot/store"
)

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

// handleBanAdd bans a single IP or a CIDR range typed into the bans page.
func (a *Admin) handleBanAdd(c *fiber.Ctx) error {
	modName := a.modName(c)
	ip := strings.TrimSpace(c.FormValue("ip"))
	if ip == "" {
		return fiber.NewError(fiber.StatusBadRequest, "ip is required")
	}
	ban := &store.Ban{IP: ip, Reason: strings.TrimSpace(c.FormValue("reason")), By: modName, Created: time.Now()}
	d, err := parseOptionalDuration(strings.TrimSpace(c.FormValue("duration")))
	if err != nil {
		return err
	}
	if d > 0 {
		ban.Expires = ban.Created.Add(d)
	}
	if err := a.Store.PutBan(ban); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, err.Error())
	}
	ip = ban.IP // normalised by the store
	a.Log.Info("mod action", "mod", modName, "action", "ban", "ip", ip)
	return a.redirectMsg(c, "/bans", "Banned "+ip)
}

func (a *Admin) handleBanRemove(c *fiber.Ctx) error {
	modName := a.modName(c)
	ip := strings.TrimSpace(c.FormValue("ip"))
	if err := a.Store.DeleteBan(ip); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, err.Error())
	}
	a.Log.Info("mod action", "mod", modName, "action", "unban", "ip", ip)
	return a.redirectMsg(c, "/bans", "Unbanned "+ip)
}
