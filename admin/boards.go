package admin

import (
	"fmt"
	"strings"

	"github.com/gofiber/fiber/v3"

	"github.com/indrora/bergamot/config"
)

// Board configuration pages: list, add, edit and remove boards. Admin-only
// (authz.ObjBoardConfig). The per-board thread listing a mod uses lives in
// pages.go; these pages edit the config file.

// boardSetting is one overridable setting as the form shows it.
type boardSetting struct {
	config.BoardKey
	Value   string // the board's explicit value, "" = inherits
	Default string // what board_defaults gives, shown as a hint
}

// boardForm is the template view of one board entry.
type boardForm struct {
	Name, Title, Description string
	Settings                 []boardSetting
	IsNew                    bool
}

func (a *Admin) handleBoards(c fiber.Ctx) error {
	cfg := a.Cfg.Get()
	type row struct {
		config.Board
		Overrides int
	}
	rows := make([]row, 0, len(cfg.Boards))
	for _, b := range cfg.Boards {
		ov, _ := a.Cfg.BoardOverrides(b.Name)
		rows = append(rows, row{Board: b, Overrides: len(ov)})
	}
	data := a.base(c)
	data["Title"] = "Admin: boards"
	data["Rows"] = rows
	return c.Render("admin/boards", data)
}

// newBoardForm builds the form rows from the board's explicit overrides.
func (a *Admin) newBoardForm(name, title, desc string, overrides map[string]string, isNew bool) boardForm {
	defaults := a.Cfg.Get().BoardDefaults
	f := boardForm{Name: name, Title: title, Description: desc, IsNew: isNew}
	for _, k := range config.BoardKeys {
		f.Settings = append(f.Settings, boardSetting{BoardKey: k, Value: overrides[k.Key], Default: config.SettingText(defaults, k.Key)})
	}
	return f
}

func (a *Admin) boardFormData(c fiber.Ctx, f boardForm, errMsg string) fiber.Map {
	data := a.base(c)
	if f.IsNew {
		data["Title"] = "Admin: add board"
	} else {
		data["Title"] = "Admin: edit /" + f.Name + "/"
	}
	data["Form"] = f
	data["Error"] = errMsg
	return data
}

func (a *Admin) handleBoardNew(c fiber.Ctx) error {
	return c.Render("admin/board_edit", a.boardFormData(c, a.newBoardForm("", "", "", nil, true), ""))
}

func (a *Admin) handleBoardEdit(c fiber.Ctx) error {
	name := c.Params("board")
	b, ok := a.Cfg.Get().Board(name)
	if !ok {
		return fiber.ErrNotFound
	}
	ov, _ := a.Cfg.BoardOverrides(name)
	data := a.boardFormData(c, a.newBoardForm(b.Name, b.Title, b.Description, ov, false), "")
	// Logins that would go with the board, so the remove form can say so.
	data["OnlyMods"] = a.Cfg.Get().ModsOnlyOn(name)
	return c.Render("admin/board_edit", data)
}

// handleBoardSave handles both the add form (no :board) and the edit form.
// Blank setting fields mean "inherit board_defaults" and are removed from
// the entry; anything typed becomes an explicit override.
func (a *Admin) handleBoardSave(c fiber.Ctx) error {
	me := a.modName(c)
	name := c.Params("board")
	isNew := name == ""
	if isNew {
		name = strings.ToLower(strings.TrimSpace(c.FormValue("name")))
	}
	overrides := map[string]string{}
	for _, k := range config.BoardKeys {
		if v := strings.TrimSpace(c.FormValue(k.Key)); v != "" {
			overrides[k.Key] = v
		}
	}
	e := config.BoardEdit{
		Name:        name,
		Title:       strings.TrimSpace(c.FormValue("title")),
		Description: strings.TrimSpace(c.FormValue("description")),
		Overrides:   overrides,
	}
	fail := func(msg string) error {
		c.Status(fiber.StatusBadRequest)
		return c.Render("admin/board_edit", a.boardFormData(c, a.newBoardForm(e.Name, e.Title, e.Description, overrides, isNew), msg))
	}

	cfg := a.Cfg.Get()
	if isNew {
		if name == "" || len(name) > 32 {
			return fail("Name is required: 1 to 32 characters, a-z, 0-9 and dashes.")
		}
		if _, exists := cfg.Board(name); exists {
			return fail("A board with that name already exists.")
		}
		// Keep the board namespace clear of the app's own top-level paths.
		switch name {
		case "admin", "static", "api", "monitor", "files":
			return fail("That name is reserved.")
		}
	} else if _, exists := cfg.Board(name); !exists {
		return fiber.ErrNotFound
	}
	if err := a.Cfg.PutBoard(e, nil); err != nil {
		// Validate's messages are already phrased for humans.
		return fail(err.Error())
	}
	what := "updated"
	if isNew {
		what = "added"
	}
	a.Log.Infow("board "+what, "mod", me, "board", name, "overrides", len(overrides))
	return a.redirectMsg(c, "/boards", "Board /"+name+"/ "+what+".")
}

// handleBoardRemove drops the board from the config, which also takes it
// out of every mod's board list (mods who only had this board lose their
// login). With "purge" ticked the board's threads, posts, stats and files
// are deleted too; otherwise they stay in the store and come back if a
// board of the same name is added again.
func (a *Admin) handleBoardRemove(c fiber.Ctx) error {
	me := a.modName(c)
	name := c.Params("board")
	if c.FormValue("confirm") != name {
		return fiber.NewError(fiber.StatusBadRequest, "Type the board's name to confirm removal.")
	}
	purge := c.FormValue("purge") != ""
	removedMods, err := a.Cfg.DeleteBoard(name, nil)
	if err != nil {
		return fiber.NewError(fiber.StatusBadRequest, err.Error())
	}
	a.Log.Infow("board removed", "mod", me, "board", name, "purge", purge, "mods_removed", removedMods)
	msg := "Board /" + name + "/ removed."
	if len(removedMods) > 0 {
		msg += " Logins removed with it: " + strings.Join(removedMods, ", ") + "."
	}
	if !purge {
		return a.redirectMsg(c, "/boards", msg+" Its posts remain in the database.")
	}
	// The board is out of the config now, so nothing can post to it while
	// the purge runs. A failure here leaves a partly emptied board that a
	// re-add plus another remove-with-purge would finish.
	r, files, err := a.PurgeBoard(name)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "board removed, but purging its content failed: "+err.Error())
	}
	return a.redirectMsg(c, "/boards", fmt.Sprintf("%s Deleted %d threads, %d posts and %d files.", msg, r.Threads, r.Posts, files))
}
