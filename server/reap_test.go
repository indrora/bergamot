package server

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/indrora/bergamot/config"
	"github.com/indrora/bergamot/store"
	"github.com/indrora/bergamot/upload"
)

func TestReap(t *testing.T) {
	s := testServer(t, config.Board{Name: "b", BoardSettings: config.BoardSettings{Retain: 24 * time.Hour, Pages: 10, ThreadsPerPage: 10}})
	dir := t.TempDir()
	s.Uploads = &upload.Pipeline{Dir: dir}
	now := time.Now()
	old := now.Add(-48 * time.Hour)

	touch := func(name string, when time.Time) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("xxxx"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, when, when); err != nil {
			t.Fatal(err)
		}
		return p
	}

	// Thread 1: hidden long ago, with an upload on the OP. Must go.
	up1 := &store.Upload{UUID: "aaaa", Ext: ".png", Board: "b", Post: 1}
	touch("aaaa.png", old)
	if err := s.Store.CreateThread(
		&store.Thread{ID: 1, Board: "b", Created: old, Bumped: old, Hidden: true, HiddenAt: old, HiddenReason: "pruned"},
		&store.Post{ID: 1, Board: "b", Thread: 1, Created: old, Upload: up1}); err != nil {
		t.Fatal(err)
	}
	if err := s.Store.AddReply(&store.Post{ID: 2, Board: "b", Thread: 1, Created: old}, true); err != nil {
		t.Fatal(err)
	}
	// Thread 3: hidden just now. Must stay.
	if err := s.Store.CreateThread(
		&store.Thread{ID: 3, Board: "b", Created: now, Bumped: now, Hidden: true, HiddenAt: now},
		&store.Post{ID: 3, Board: "b", Thread: 3, Created: now}); err != nil {
		t.Fatal(err)
	}
	// Thread 4: visible, with one old hidden reply (no HiddenAt: falls back
	// to Created) and one fresh hidden reply.
	if err := s.Store.CreateThread(
		&store.Thread{ID: 4, Board: "b", Created: old, Bumped: now},
		&store.Post{ID: 4, Board: "b", Thread: 4, Created: old}); err != nil {
		t.Fatal(err)
	}
	up5 := &store.Upload{UUID: "bbbb", Ext: ".jpg", Board: "b", Post: 5}
	touch("bbbb.jpg", old)
	if err := s.Store.AddReply(&store.Post{ID: 5, Board: "b", Thread: 4, Created: old, Hidden: true, Upload: up5}, true); err != nil {
		t.Fatal(err)
	}
	if err := s.Store.AddReply(&store.Post{ID: 6, Board: "b", Thread: 4, Created: now, Hidden: true, HiddenAt: now}, true); err != nil {
		t.Fatal(err)
	}
	// Files: an old orphan (goes), a fresh orphan (stays), a temp file (stays).
	orphan := touch("cccc.gif", old)
	fresh := touch("dddd.gif", now)
	tmp := touch(".incoming-1", old)

	r := s.Reap(now)
	if r.Errors != 0 {
		t.Fatalf("errors: %+v", r)
	}
	if r.Threads != 1 || r.Posts != 3 || r.Files != 3 || r.Bytes != 4 {
		t.Errorf("result = %+v, want 1 thread, 3 posts, 3 files, 4 bytes", r)
	}
	if _, err := s.Store.GetThread("b", 1); err == nil {
		t.Error("thread 1 still exists")
	}
	if _, err := s.Store.GetThread("b", 3); err != nil {
		t.Error("thread 3 was reaped")
	}
	if _, err := s.Store.GetPost("b", 5); err == nil {
		t.Error("post 5 still exists")
	}
	if _, err := s.Store.GetPost("b", 6); err != nil {
		t.Error("post 6 was reaped")
	}
	for _, p := range []string{filepath.Join(dir, "aaaa.png"), filepath.Join(dir, "bbbb.jpg"), orphan} {
		if _, err := os.Stat(p); err == nil {
			t.Errorf("%s still exists", filepath.Base(p))
		}
	}
	for _, p := range []string{fresh, tmp} {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("%s was removed", filepath.Base(p))
		}
	}

	// Everything reaped shows up in the stats, orphans under "-".
	ser, err := s.StatSeries("", now, 24*time.Hour, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if ser.Total.ReapedPosts != 3 || ser.Total.ReapedFiles != 3 {
		t.Errorf("stats total = %+v", ser.Total)
	}
	only, _ := s.StatSeries("b", now, 24*time.Hour, time.Hour)
	if only.Total.ReapedFiles != 2 {
		t.Errorf("board-only reaped files = %d, want 2 (orphan is under %q)", only.Total.ReapedFiles, OrphanBoard)
	}

	// A second pass finds nothing.
	if r := s.Reap(now); r.Threads+r.Posts+r.Files != 0 {
		t.Errorf("second pass reaped %+v", r)
	}

	// retain 0 disables reaping of hidden content (orphans still go).
	s.Cfg.Get().Boards[0].Retain = 0
	touch("eeee.gif", old)
	if err := s.Store.PutThread(&store.Thread{ID: 3, Board: "b", Created: old, Bumped: old, Hidden: true, HiddenAt: old}); err != nil {
		t.Fatal(err)
	}
	if r := s.Reap(now); r.Threads != 0 || r.Files != 1 {
		t.Errorf("retain 0: %+v", r)
	}
}

// A board dropped from the config still has its dead content collected,
// using board_defaults' retain; its live content is left alone.
func TestReapRemovedBoard(t *testing.T) {
	s := testServer(t, config.Board{Name: "b", BoardSettings: config.BoardSettings{Retain: 24 * time.Hour, Pages: 10, ThreadsPerPage: 10}})
	s.Cfg.Get().BoardDefaults.Retain = 24 * time.Hour
	now := time.Now()
	old := now.Add(-48 * time.Hour)
	// "gone" is not in the config.
	if err := s.Store.CreateThread(
		&store.Thread{ID: 1, Board: "gone", Created: old, Bumped: old, Hidden: true, HiddenAt: old},
		&store.Post{ID: 1, Board: "gone", Thread: 1, Created: old}); err != nil {
		t.Fatal(err)
	}
	if err := s.Store.CreateThread(
		&store.Thread{ID: 2, Board: "gone", Created: old, Bumped: old},
		&store.Post{ID: 2, Board: "gone", Thread: 2, Created: old}); err != nil {
		t.Fatal(err)
	}
	r := s.Reap(now)
	if r.Errors != 0 || r.Threads != 1 || r.Posts != 1 {
		t.Fatalf("result = %+v", r)
	}
	if _, err := s.Store.GetThread("gone", 1); err == nil {
		t.Error("hidden thread on removed board survived")
	}
	if _, err := s.Store.GetThread("gone", 2); err != nil {
		t.Error("live thread on removed board was reaped")
	}
	// retain 0 in board_defaults keeps removed boards' content forever.
	s.Cfg.Get().BoardDefaults.Retain = 0
	if err := s.Store.PutThread(&store.Thread{ID: 2, Board: "gone", Created: old, Bumped: old, Hidden: true, HiddenAt: old}); err != nil {
		t.Fatal(err)
	}
	if r := s.Reap(now); r.Threads != 0 {
		t.Errorf("reaped with retain 0: %+v", r)
	}
}
