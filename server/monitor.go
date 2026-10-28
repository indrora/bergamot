package server

import (
	"time"

	"github.com/gofiber/contrib/v3/monitor"
	"github.com/gofiber/fiber/v3"

	"github.com/indrora/bergamot/authz"
)

// Monitor returns the runtime/HTTP metrics dashboard middleware.
//
// It has to sit app-wide (before recover) so every request is counted, but
// it only serves the dashboard itself at path, and only to a logged-in
// admin. Anyone else falls through to the router, where the admin app
// turns the request into a login redirect or a 403. The monitor
// package has no auth of its own, so this check is the whole gate.
func (s *Server) Monitor(path string) fiber.Handler {
	return monitor.New(monitor.Config{
		Title:       "bergamot monitor",
		Description: "Runtime and HTTP statistics for this process.",
		Footer:      "Counts cover every request on this listener since start.",
		Refresh:     3 * time.Second,
		Next: func(c fiber.Ctx) bool {
			if c.Path() != path {
				return true // not ours: pass through and count it
			}
			return !s.Can(c, authz.SiteWide, authz.ObjMonitor, authz.ActView)
		},
	})
}
