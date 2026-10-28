package authz

import (
	"testing"

	"github.com/indrora/bergamot/config"
)

func TestAllowed(t *testing.T) {
	e, err := NewEnforcer()
	if err != nil {
		t.Fatal(err)
	}
	admin := &config.Moderator{Name: "alice", Role: config.RoleAdmin}
	mod := &config.Moderator{Name: "bob", Role: config.RoleMod, Boards: []string{"b"}}
	star := &config.Moderator{Name: "carol", Role: config.RoleMod, Boards: []string{"*"}}

	cases := []struct {
		who             *config.Moderator
		board, obj, act string
		want            bool
	}{
		// mods act on posts in their boards only
		{mod, "b", ObjPost, "hide", true},
		{mod, "b", ObjPost, "ban", true},
		{mod, "b", ObjPost, "capcode", true},
		{mod, "k", ObjPost, "hide", false},
		{mod, "b", ObjBoard, ActView, true},
		{mod, "k", ObjBoard, ActView, false},
		{mod, "b", ObjStats, ActView, true},
		// mods never get site-wide objects, even with a "*" board list
		{mod, SiteWide, ObjBans, ActManage, false},
		{mod, SiteWide, ObjConfig, ActManage, false},
		{mod, SiteWide, ObjMonitor, ActView, false},
		{mod, SiteWide, ObjStats, ActAll, false},
		{mod, SiteWide, ObjStaff, ActManage, false},
		{mod, SiteWide, ObjBoardConfig, ActManage, false},
		{star, "anything", ObjPost, "delete", true},
		{star, SiteWide, ObjBans, ActManage, false},
		// admins do everything, everywhere
		{admin, "b", ObjPost, "hide", true},
		{admin, "zzz", ObjPost, "thread-delete", true},
		{admin, SiteWide, ObjBans, ActManage, true},
		{admin, SiteWide, ObjHashes, ActManage, true},
		{admin, SiteWide, ObjConfig, ActManage, true},
		{admin, SiteWide, ObjMonitor, ActView, true},
		{admin, SiteWide, ObjStats, ActAll, true},
		{admin, SiteWide, ObjStaff, ActManage, true},
		{admin, SiteWide, ObjBoardConfig, ActManage, true},
		// nobody / nonsense
		{nil, "b", ObjPost, "hide", false},
		{admin, "b", "", "hide", false},
		{mod, "b", "bogus", "x", false},
	}
	for _, c := range cases {
		who := "nil"
		if c.who != nil {
			who = c.who.Name
		}
		if got := Allowed(e, c.who, c.board, c.obj, c.act); got != c.want {
			t.Errorf("%s %s %s:%s = %v, want %v", who, c.board, c.obj, c.act, got, c.want)
		}
	}
}
