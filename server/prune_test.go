package server

import (
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/indrora/bergamot/config"
	"github.com/indrora/bergamot/store"
)

func testServer(t *testing.T, board config.Board) *Server {
	t.Helper()
	dir := t.TempDir()
	cfg := config.Default()
	cfg.Secret = "test"
	cfg.Boards = []config.Board{board}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(path, []byte("secret: test\nboards:\n  - name: "+board.Name+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	mgr, err := config.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	// Overwrite the parsed config with the richer one from the test.
	mgrCfg := mgr.Get()
	*mgrCfg = *cfg
	st, err := store.Open(filepath.Join(dir, "db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return &Server{Cfg: mgr, Store: st, Log: slog.New(slog.NewTextHandler(os.Stderr, nil))}
}

func mkThread(t *testing.T, s *Server, board string, bumped time.Time, sticky bool) uint64 {
	t.Helper()
	id, err := s.Store.NextID(board)
	if err != nil {
		t.Fatal(err)
	}
	th := &store.Thread{ID: id, Board: board, Created: bumped, Bumped: bumped, Sticky: sticky}
	op := &store.Post{ID: id, Board: board, Thread: id, Body: "op", Created: bumped}
	if err := s.Store.CreateThread(th, op); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestPruneAge(t *testing.T) {
	s := testServer(t, config.Board{Name: "a", BoardSettings: config.BoardSettings{MaxAge: time.Hour, Grace: time.Hour}})
	now := time.Now()
	old := mkThread(t, s, "a", now.Add(-2*time.Hour), false)
	fresh := mkThread(t, s, "a", now.Add(-time.Minute), false)
	stickyOld := mkThread(t, s, "a", now.Add(-48*time.Hour), true)
	s.Prune(now)
	for id, wantHidden := range map[uint64]bool{old: true, fresh: false, stickyOld: false} {
		th, err := s.Store.GetThread("a", id)
		if err != nil {
			t.Fatal(err)
		}
		if th.Hidden != wantHidden {
			t.Errorf("thread %d hidden=%v want %v (%s)", id, th.Hidden, wantHidden, th.HiddenReason)
		}
	}
}

func TestPruneThreadMaxAgeShorter(t *testing.T) {
	s := testServer(t, config.Board{Name: "a"})
	now := time.Now()
	id := mkThread(t, s, "a", now.Add(-30*time.Minute), false)
	th, _ := s.Store.GetThread("a", id)
	th.MaxAge = 10 * time.Minute
	if err := s.Store.PutThread(th); err != nil {
		t.Fatal(err)
	}
	s.Prune(now)
	th, _ = s.Store.GetThread("a", id)
	if !th.Hidden {
		t.Error("thread-level max age should have hidden the thread")
	}
}

func TestPrunePageLimitWithGrace(t *testing.T) {
	s := testServer(t, config.Board{Name: "a", BoardSettings: config.BoardSettings{ThreadsPerPage: 1, Pages: 2, Grace: time.Hour}})
	now := time.Now()
	// Three threads; only two fit. The oldest falls off.
	oldest := mkThread(t, s, "a", now.Add(-3*time.Hour), false)
	mkThread(t, s, "a", now.Add(-2*time.Hour), false)
	mkThread(t, s, "a", now.Add(-time.Hour), false)
	s.Prune(now.Add(-2*time.Hour - time.Minute)) // oldest is 59m past its bump: within grace
	th, _ := s.Store.GetThread("a", oldest)
	if th.Hidden {
		t.Fatal("hidden before grace elapsed")
	}
	s.Prune(now)
	th, _ = s.Store.GetThread("a", oldest)
	if !th.Hidden {
		t.Fatal("oldest thread should be pruned after grace")
	}
	vis, _ := s.Store.ListThreads("a", false)
	if len(vis) != 2 {
		t.Fatalf("visible threads = %d, want 2", len(vis))
	}
}
