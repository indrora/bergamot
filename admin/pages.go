package admin

import (
	"fmt"
	"strings"

	"github.com/gofiber/fiber/v3"

	"github.com/indrora/bergamot/authz"
	"github.com/indrora/bergamot/config"
	"github.com/indrora/bergamot/store"
)

// boardStat is one row of the dashboard.
type boardStat struct {
	Board   config.Board
	Visible int
	Hidden  int
}

func (a *Admin) handleDashboard(c fiber.Ctx) error {
	mod, _ := a.Mod(c)
	var stats []boardStat
	// Only the boards this moderator may act on.
	for _, b := range a.ModBoards(mod) {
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
	// Counts only; a failure here just shows zero rather than a 500.
	bans, _ := a.Store.ListBans()
	hashes, _ := a.Store.ListHashBlocks()
	data := a.base(c)
	data["Stats"] = stats
	data["BanCount"] = len(bans)
	data["HashCount"] = len(hashes)
	return c.Render("admin/dashboard", data)
}

// threadRow is one thread on the per-board listing, including hidden ones.
type threadRow struct {
	*store.Thread
	Subject string
	Href    string
	ModHref string
	Expired bool
}

func (a *Admin) handleBoard(c fiber.Ctx) error {
	b, ok := a.Cfg.Get().Board(c.Params("board"))
	if !ok {
		return fiber.ErrNotFound
	}
	if err := a.allow(c, b.Name, authz.ObjBoard, authz.ActView); err != nil {
		return err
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
		// A missing OP (mid-delete) just leaves the subject blank.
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

// snippet collapses whitespace and truncates s to n runes with an ellipsis.
func snippet(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	r := []rune(s)
	if len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}
