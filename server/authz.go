package server

import (
	"sync"

	"github.com/casbin/casbin/v3"
	"github.com/gofiber/fiber/v3"

	"github.com/indrora/bergamot/authz"
	"github.com/indrora/bergamot/config"
)

// Permission checks shared by the public app (inline tools, capcodes,
// hidden-content visibility, the monitor) and the admin app.

var (
	enforcerOnce sync.Once
	enforcer     *casbin.Enforcer
	enforcerErr  error
)

// Enforcer returns the process-wide casbin enforcer. The policy is static
// (see package authz), so one instance serves every app.
func Enforcer() *casbin.Enforcer {
	enforcerOnce.Do(func() { enforcer, enforcerErr = authz.NewEnforcer() })
	if enforcerErr != nil {
		// A broken built-in policy is a programming error; fail closed by
		// returning nil, which Allowed treats as "no".
		return nil
	}
	return enforcer
}

// Can reports whether the request's logged-in moderator may do act on
// obj for board (a board name or authz.SiteWide).
func (s *Server) Can(c fiber.Ctx, board, obj, act string) bool {
	mod, ok := s.Mod(c)
	if !ok {
		return false
	}
	return authz.Allowed(Enforcer(), mod, board, obj, act)
}

// ModBoards returns the boards mod may moderate, in config order.
func (s *Server) ModBoards(mod *config.Moderator) []config.Board {
	if mod == nil {
		return nil
	}
	cfg := s.Cfg.Get()
	var out []config.Board
	for _, b := range cfg.Boards {
		if mod.Moderates(b.Name) {
			out = append(out, b)
		}
	}
	return out
}
