package admin

import (
	"net/url"
	"strings"

	"github.com/gofiber/fiber/v3"
)

func (a *Admin) handleConfigForm(c fiber.Ctx) error {
	data := a.base(c)
	data["Title"] = "Admin: config"
	data["Config"] = string(a.Cfg.Raw())
	data["Path"] = a.Cfg.Path()
	data["Error"] = c.Query("err")
	return c.Render("admin/config", data)
}

// handleConfigSave writes the submitted YAML through the config manager,
// which validates it and reloads on success. Invalid config is rejected
// and the error shown on the form; the running config is untouched.
func (a *Admin) handleConfigSave(c fiber.Ctx) error {
	modName := a.modName(c)
	raw := strings.ReplaceAll(c.FormValue("config"), "\r\n", "\n")
	if err := a.Cfg.Save([]byte(raw)); err != nil {
		a.Log.Warnw("config save rejected", "mod", modName, "err", err)
		return c.Redirect().Status(fiber.StatusSeeOther).To(a.url("/config?err=" + url.QueryEscape(err.Error())))
	}
	a.Log.Infow("config saved", "mod", modName)
	return a.redirectMsg(c, "/config", "Saved and reloaded.")
}
