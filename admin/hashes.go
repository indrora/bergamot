package admin

import (
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"

	"github.com/indrora/bergamot/store"
)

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
	modName := a.modName(c)
	h := strings.ToLower(strings.TrimSpace(c.FormValue("hash")))
	hb := &store.HashBlock{Hash: h, Reason: strings.TrimSpace(c.FormValue("reason")), By: modName, Created: time.Now()}
	// The store validates the hash shape and rejects garbage.
	if err := a.Store.PutHashBlock(hb); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, err.Error())
	}
	a.Log.Info("mod action", "mod", modName, "action", "blockhash", "hash", h)
	return a.redirectMsg(c, "/hashes", "Blocked.")
}

func (a *Admin) handleHashRemove(c *fiber.Ctx) error {
	modName := a.modName(c)
	h := strings.ToLower(strings.TrimSpace(c.FormValue("hash")))
	if err := a.Store.DeleteHashBlock(h); err != nil {
		return err
	}
	a.Log.Info("mod action", "mod", modName, "action", "unblockhash", "hash", h)
	return a.redirectMsg(c, "/hashes", "Unblocked.")
}
