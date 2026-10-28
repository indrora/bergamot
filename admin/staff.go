package admin

import (
	"errors"
	"strings"

	"github.com/gofiber/fiber/v3"
	"golang.org/x/crypto/bcrypt"

	"github.com/indrora/bergamot/config"
)

// Staff pages: list, add, edit and remove moderator logins. Admin-only
// (authz.ObjStaff). Changes are written to the config file through
// config.Manager, which validates and reloads, so they take effect at
// once and survive a restart.

// staffForm is the template view of one moderator entry.
type staffForm struct {
	Name    string
	Role    string
	Capcode string
	Boards  map[string]bool // board name -> checked
	Star    bool            // moderates every board
	IsNew   bool
	Self    bool // the logged-in admin's own entry
}

func (a *Admin) handleStaff(c fiber.Ctx) error {
	data := a.base(c)
	data["Title"] = "Admin: staff"
	data["Staff"] = a.Cfg.Get().Moderators
	return c.Render("admin/staff", data)
}

// staffFormData builds the template data for the add/edit form.
func (a *Admin) staffFormData(c fiber.Ctx, f staffForm, errMsg string) fiber.Map {
	data := a.base(c)
	if f.IsNew {
		data["Title"] = "Admin: add staff"
	} else {
		data["Title"] = "Admin: edit " + f.Name
	}
	data["Form"] = f
	data["Error"] = errMsg
	data["AllBoards"] = a.Cfg.Get().Boards
	return data
}

func (a *Admin) handleStaffNew(c fiber.Ctx) error {
	return c.Render("admin/staff_edit", a.staffFormData(c, staffForm{IsNew: true, Role: config.RoleMod, Boards: map[string]bool{}}, ""))
}

func (a *Admin) handleStaffEdit(c fiber.Ctx) error {
	name := c.Params("name")
	mod, ok := a.Cfg.Get().Moderator(name)
	if !ok {
		return fiber.ErrNotFound
	}
	f := staffForm{Name: mod.Name, Role: mod.Role, Capcode: mod.Capcode, Boards: map[string]bool{}, Self: mod.Name == a.modName(c)}
	for _, b := range mod.Boards {
		if b == "*" {
			f.Star = true
		} else {
			f.Boards[b] = true
		}
	}
	return c.Render("admin/staff_edit", a.staffFormData(c, f, ""))
}

// readStaffForm turns the submitted form into a staffForm, without
// validating it. name is the route parameter for edits, "" for adds.
func readStaffForm(c fiber.Ctx, name string) staffForm {
	f := staffForm{
		Name:    name,
		Role:    strings.TrimSpace(c.FormValue("role")),
		Capcode: strings.TrimSpace(c.FormValue("capcode")),
		Boards:  map[string]bool{},
		Star:    c.FormValue("allboards") != "",
		IsNew:   name == "",
	}
	if f.IsNew {
		f.Name = strings.TrimSpace(c.FormValue("name"))
	}
	for _, b := range c.Request().PostArgs().PeekMulti("boards") {
		if s := strings.TrimSpace(string(b)); s != "" {
			f.Boards[s] = true
		}
	}
	return f
}

// handleStaffSave handles both the add form (no :name) and the edit form.
func (a *Admin) handleStaffSave(c fiber.Ctx) error {
	me := a.modName(c)
	f := readStaffForm(c, c.Params("name"))
	f.Self = !f.IsNew && f.Name == me
	fail := func(msg string) error {
		c.Status(fiber.StatusBadRequest)
		return c.Render("admin/staff_edit", a.staffFormData(c, f, msg))
	}

	cfg := a.Cfg.Get()
	if f.IsNew {
		if f.Name == "" || len(f.Name) > 64 || strings.ContainsAny(f.Name, "/?#%\\ \t\r\n") {
			return fail("Name is required: up to 64 characters, no spaces or slashes.")
		}
		if _, exists := cfg.Moderator(f.Name); exists {
			return fail("A login with that name already exists.")
		}
	} else if _, exists := cfg.Moderator(f.Name); !exists {
		return fiber.ErrNotFound
	}
	if f.Role != config.RoleAdmin && f.Role != config.RoleMod {
		return fail("Pick a role.")
	}
	if f.Self && f.Role != config.RoleAdmin {
		return fail("You cannot remove your own admin role.")
	}

	e := config.ModeratorEdit{Name: f.Name, Role: f.Role, Capcode: f.Capcode}
	if f.Role == config.RoleMod {
		if f.Star {
			e.Boards = []string{"*"}
		} else {
			// Keep config order rather than map order.
			for _, b := range cfg.Boards {
				if f.Boards[b.Name] {
					e.Boards = append(e.Boards, b.Name)
				}
			}
			if len(e.Boards) == 0 {
				return fail("A mod needs at least one board.")
			}
		}
	}

	// Password: required for a new login, optional (keep) on edit.
	pw := c.FormValue("password")
	if pw == "" && f.IsNew {
		return fail("A password is required for a new login.")
	}
	if pw != "" {
		if len(pw) < 8 {
			return fail("Password must be at least 8 characters.")
		}
		if len(pw) > 72 {
			return fail("Password must be at most 72 bytes (a bcrypt limit).")
		}
		if pw != c.FormValue("password2") {
			return fail("Passwords do not match.")
		}
		h, err := bcrypt.GenerateFromPassword([]byte(pw), bcrypt.DefaultCost)
		if err != nil {
			return err
		}
		e.PasswordHash = string(h)
	}

	if err := a.Cfg.PutModerator(e, requireAnAdmin); err != nil {
		return fail(err.Error())
	}
	what := "updated"
	if f.IsNew {
		what = "added"
	}
	a.Log.Infow("staff "+what, "mod", me, "name", f.Name, "role", f.Role, "boards", e.Boards)
	return a.redirectMsg(c, "/staff", "Login "+f.Name+" "+what+".")
}

func (a *Admin) handleStaffRemove(c fiber.Ctx) error {
	me := a.modName(c)
	name := c.Params("name")
	if name == me {
		return fiber.NewError(fiber.StatusBadRequest, "You cannot remove your own login.")
	}
	if c.FormValue("confirm") != name {
		return fiber.NewError(fiber.StatusBadRequest, "Type the login's name to confirm removal.")
	}
	if err := a.Cfg.DeleteModerator(name, requireAnAdmin); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, err.Error())
	}
	a.Log.Infow("staff removed", "mod", me, "name", name)
	return a.redirectMsg(c, "/staff", "Login "+name+" removed.")
}

// requireAnAdmin refuses a config that would leave nobody able to manage
// the site. It runs on the result of every staff edit.
func requireAnAdmin(cfg *config.Config) error {
	for i := range cfg.Moderators {
		if cfg.Moderators[i].IsAdmin() {
			return nil
		}
	}
	return errors.New("that would leave no admin; promote someone else first")
}
