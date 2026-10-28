package admin

import (
	"time"

	"github.com/gofiber/fiber/v3"

	"github.com/indrora/bergamot/authz"
	"github.com/indrora/bergamot/server"
)

// statRange is one of the selectable windows on the stats page.
type statRange struct {
	Name  string
	Span  time.Duration
	Step  time.Duration
	Label string // row label layout
}

var statRanges = []statRange{
	{"24h", 24 * time.Hour, time.Hour, "Jan 2 15:04"},
	{"7d", 7 * 24 * time.Hour, 24 * time.Hour, "2006-01-02"},
	{"30d", 30 * 24 * time.Hour, 24 * time.Hour, "2006-01-02"},
}

// statRow is a series row plus the bar widths the template draws.
type statRow struct {
	server.StatRow
	Label          string
	ViewsPct       int
	ThreadsPct     int
	RepliesPct     int
	ReapedPostsPct int
	ReapedFilesPct int
}

// handleStats renders activity over time for one board or all of them.
// ?board=<name> picks a board, ?range=24h|7d|30d the window. With a JSON
// Accept header it returns the raw series.
func (a *Admin) handleStats(c fiber.Ctx) error {
	cfg := a.Cfg.Get()
	mod, _ := a.Mod(c)
	board := c.Query("board")
	if board == "" {
		// All boards is an admin view; a mod lands on their first board.
		if !a.Can(c, authz.SiteWide, authz.ObjStats, authz.ActAll) {
			mine := a.ModBoards(mod)
			if len(mine) == 0 {
				return errForbidden
			}
			board = mine[0].Name
		}
	} else {
		if _, ok := cfg.Board(board); !ok {
			return fiber.ErrNotFound
		}
		if err := a.allow(c, board, authz.ObjStats, authz.ActView); err != nil {
			return err
		}
	}
	rng := statRanges[0]
	if want := c.Query("range"); want != "" {
		found := false
		for _, r := range statRanges {
			if r.Name == want {
				rng, found = r, true
				break
			}
		}
		if !found {
			return fiber.NewError(fiber.StatusBadRequest, "unknown range")
		}
	}

	series, err := a.StatSeries(board, time.Now(), rng.Span, rng.Step)
	if err != nil {
		return err
	}
	if server.WantsJSON(c) {
		return c.JSON(series)
	}

	// Bars are scaled to the busiest row of each metric.
	var maxV, maxT, maxR, maxRP, maxRF uint64
	for _, r := range series.Rows {
		maxV, maxT, maxR = max(maxV, r.Views), max(maxT, r.Threads), max(maxR, r.Replies)
		maxRP, maxRF = max(maxRP, r.ReapedPosts), max(maxRF, r.ReapedFiles)
	}
	pct := func(n, max uint64) int {
		if max == 0 {
			return 0
		}
		return int(n * 100 / max)
	}
	rows := make([]statRow, len(series.Rows))
	for i, r := range series.Rows {
		rows[i] = statRow{
			StatRow:    r,
			Label:      r.Start.Format(rng.Label),
			ViewsPct:   pct(r.Views, maxV),
			ThreadsPct: pct(r.Threads, maxT),
			RepliesPct: pct(r.Replies, maxR),

			ReapedPostsPct: pct(r.ReapedPosts, maxRP),
			ReapedFilesPct: pct(r.ReapedFiles, maxRF),
		}
	}

	data := a.base(c)
	data["Title"] = "Admin: stats"
	data["Board"] = board
	data["Range"] = rng.Name
	data["Ranges"] = statRanges
	data["Series"] = series
	data["Rows"] = rows
	data["Stepped"] = "hour"
	if rng.Step >= 24*time.Hour {
		data["Stepped"] = "day"
	}
	return c.Render("admin/stats", data)
}
