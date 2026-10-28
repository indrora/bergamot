// Package authz decides what a logged-in moderator may do, using casbin
// RBAC.
//
// Two roles exist. A "mod" may act on posts, threads and the board pages
// of the boards listed in their config entry. An "admin" inherits that
// for every board and additionally manages the site-wide pages (bans,
// hash blocklist, config, monitor, all-board stats, staff and board
// configuration).
//
// The role-to-permission policy is static and lives here. Which role a
// moderator holds and which boards they moderate come from the config,
// read at request time, so a config reload takes effect immediately
// without rebuilding the enforcer.
package authz

import (
	"fmt"

	"github.com/casbin/casbin/v3"
	"github.com/casbin/casbin/v3/model"

	"github.com/indrora/bergamot/config"
)

// Objects (what) and actions (how) used in policy and checks.
const (
	ObjPost        = "post"         // a post or thread on a board; act = admin action name or "capcode"
	ObjBoard       = "board"        // a board's admin listing, hidden content, inline tools; act = ActView
	ObjStats       = "stats"        // act = ActView (own boards) or ActAll (every board)
	ObjBans        = "bans"         // site-wide; act = ActManage
	ObjHashes      = "hashes"       // site-wide; act = ActManage
	ObjConfig      = "config"       // site-wide; act = ActManage
	ObjMonitor     = "monitor"      // site-wide; act = ActView
	ObjStaff       = "staff"        // site-wide; moderator logins and roles; act = ActManage
	ObjBoardConfig = "board-config" // site-wide; add/edit/remove boards; act = ActManage

	ActView   = "view"
	ActManage = "manage"
	ActAll    = "all"
	ActAny    = "*"

	// SiteWide is the board argument for things that are not per-board.
	SiteWide = "*"
)

// modelText is the casbin model: subject is a role, g gives role
// inheritance, keyMatch lets "*" stand for anything.
const modelText = `
[request_definition]
r = sub, obj, act

[policy_definition]
p = sub, obj, act

[role_definition]
g = _, _

[policy_effect]
e = some(where (p.eft == allow))

[matchers]
m = g(r.sub, p.sub) && keyMatch(r.obj, p.obj) && keyMatch(r.act, p.act)
`

// policy is the role -> permission table. Keep it small and obvious.
var policy = [][]string{
	{config.RoleMod, ObjPost, ActAny},
	{config.RoleMod, ObjBoard, ActView},
	{config.RoleMod, ObjStats, ActView},
	{config.RoleAdmin, ObjStats, ActAll},
	{config.RoleAdmin, ObjBans, ActManage},
	{config.RoleAdmin, ObjHashes, ActManage},
	{config.RoleAdmin, ObjConfig, ActManage},
	{config.RoleAdmin, ObjMonitor, ActView},
	{config.RoleAdmin, ObjStaff, ActManage},
	{config.RoleAdmin, ObjBoardConfig, ActManage},
}

// grouping: admin inherits everything a mod can do.
var grouping = [][]string{
	{config.RoleAdmin, config.RoleMod},
}

// NewEnforcer builds the enforcer with the built-in model and policy.
func NewEnforcer() (*casbin.Enforcer, error) {
	m, err := model.NewModelFromString(modelText)
	if err != nil {
		return nil, fmt.Errorf("authz model: %w", err)
	}
	e, err := casbin.NewEnforcer(m)
	if err != nil {
		return nil, fmt.Errorf("authz enforcer: %w", err)
	}
	if _, err := e.AddPolicies(policy); err != nil {
		return nil, fmt.Errorf("authz policy: %w", err)
	}
	if _, err := e.AddGroupingPolicies(grouping); err != nil {
		return nil, fmt.Errorf("authz grouping: %w", err)
	}
	return e, nil
}

// Allowed reports whether mod may perform act on obj for board. board is
// a board name or SiteWide. A nil moderator is never allowed anything.
//
// The board scope is checked here, from the moderator's config entry;
// the role's permissions are checked by casbin.
func Allowed(e *casbin.Enforcer, mod *config.Moderator, board, obj, act string) bool {
	if e == nil || mod == nil || obj == "" || act == "" {
		return false
	}
	if board == SiteWide {
		if !mod.IsAdmin() {
			return false
		}
	} else if !mod.Moderates(board) {
		return false
	}
	ok, err := e.Enforce(mod.Role, obj, act)
	return err == nil && ok
}
