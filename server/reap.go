package server

import (
	"time"

	"github.com/indrora/bergamot/config"
	"github.com/indrora/bergamot/store"
)

// The reaper deletes for good what pruning and moderation only hid, once
// it has been hidden longer than the board's retain setting, and sweeps
// the uploads directory for files no record points at. Everything it
// removes is counted into the activity stats (reaped_posts and
// reaped_files per board; orphan files under the pseudo-board "-").
//
// Boards are taken from the store, not only the config, so a board that
// was removed from the config (without a purge) keeps having its dead
// content collected, under board_defaults' retain.

// OrphanBoard is the stats board name used for files with no record.
const OrphanBoard = "-"

// orphanMinAge keeps the sweep away from uploads still being written:
// the file lands on disk before its record is committed with the post.
const orphanMinAge = 15 * time.Minute

// ReapResult summarises one pass.
type ReapResult struct {
	Threads int   // hidden threads deleted
	Posts   int   // posts deleted, OPs and replies, including those in deleted threads
	Files   int   // upload files removed, orphans included
	Bytes   int64 // bytes freed by orphan removal (record-backed sizes are not re-stat'ed)
	Errors  int
}

// hiddenSince picks the time to measure retention from.
func hiddenSince(hiddenAt, fallback time.Time) time.Time {
	if !hiddenAt.IsZero() {
		return hiddenAt
	}
	return fallback
}

// Reap runs one pass. Safe to call repeatedly.
func (s *Server) Reap(now time.Time) ReapResult {
	var r ReapResult
	cfg := s.Cfg.Get()
	for _, b := range s.reapBoards(cfg, &r) {
		if b.Retain <= 0 {
			continue // retain 0 = keep hidden content forever
		}
		cutoff := now.Add(-b.Retain)

		threads, err := s.Store.ListHiddenThreads(b.Name)
		if err != nil {
			s.Log.Errorw("reap: list threads", "board", b.Name, "err", err)
			r.Errors++
			continue
		}
		for _, t := range threads {
			if !hiddenSince(t.HiddenAt, t.Bumped).Before(cutoff) {
				continue
			}
			ups, err := s.Store.DeleteThread(b.Name, t.ID)
			if err != nil {
				s.Log.Errorw("reap: delete thread", "board", b.Name, "thread", t.ID, "err", err)
				r.Errors++
				continue
			}
			r.Threads++
			posts := t.Replies + 1
			r.Posts += posts
			s.countN(b.Name, MetricReapedPosts, uint64(posts), now)
			r.Files += s.removeUploads(b.Name, ups, now)
			s.Log.Infow("reaped thread", "board", b.Name, "thread", t.ID, "posts", posts, "files", len(ups), "reason", t.HiddenReason)
		}

		replies, err := s.Store.ListHiddenReplies(b.Name)
		if err != nil {
			s.Log.Errorw("reap: list replies", "board", b.Name, "err", err)
			r.Errors++
			continue
		}
		for _, p := range replies {
			if !hiddenSince(p.HiddenAt, p.Created).Before(cutoff) {
				continue
			}
			up, err := s.Store.DeletePost(b.Name, p.ID)
			if err != nil {
				if err == store.ErrNotFound {
					continue // its thread went above
				}
				s.Log.Errorw("reap: delete post", "board", b.Name, "post", p.ID, "err", err)
				r.Errors++
				continue
			}
			r.Posts++
			s.countN(b.Name, MetricReapedPosts, 1, now)
			if up != nil {
				r.Files += s.removeUploads(b.Name, []*store.Upload{up}, now)
			}
			s.Log.Infow("reaped post", "board", b.Name, "post", p.ID, "reason", p.HiddenReason)
		}
	}

	files, bytes := s.sweepOrphans(now, &r)
	r.Files += files
	r.Bytes += bytes
	return r
}

// reapBoards returns the boards to collect: every configured board with
// its own settings, then every board the store knows that the config no
// longer lists, running under board_defaults.
func (s *Server) reapBoards(cfg *config.Config, r *ReapResult) []*config.Board {
	out := make([]*config.Board, 0, len(cfg.Boards))
	known := make(map[string]bool, len(cfg.Boards))
	for i := range cfg.Boards {
		out = append(out, &cfg.Boards[i])
		known[cfg.Boards[i].Name] = true
	}
	names, err := s.Store.Boards()
	if err != nil {
		s.Log.Errorw("reap: list boards", "err", err)
		r.Errors++
		return out
	}
	for _, name := range names {
		if known[name] {
			continue
		}
		out = append(out, &config.Board{Name: name, BoardSettings: cfg.BoardDefaults})
	}
	return out
}

// removeUploads deletes the files behind upload records and counts them.
func (s *Server) removeUploads(board string, ups []*store.Upload, now time.Time) int {
	if s.Uploads == nil {
		return 0
	}
	n := 0
	for _, up := range ups {
		if err := s.Uploads.Remove(up); err != nil {
			s.Log.Warnw("reap: remove file", "uuid", up.UUID, "err", err)
			continue
		}
		n++
	}
	if n > 0 {
		s.countN(board, MetricReapedFiles, uint64(n), now)
	}
	return n
}

// sweepOrphans removes files in the uploads directory that have no upload
// record. Recent files are skipped because a post's record is written
// after its file.
func (s *Server) sweepOrphans(now time.Time, r *ReapResult) (int, int64) {
	if s.Uploads == nil || s.Uploads.Dir == "" {
		return 0, 0
	}
	known, err := s.Store.UploadUUIDs()
	if err != nil {
		s.Log.Errorw("reap: list uploads", "err", err)
		r.Errors++
		return 0, 0
	}
	files, err := s.Uploads.ListFiles()
	if err != nil {
		s.Log.Errorw("reap: list files", "dir", s.Uploads.Dir, "err", err)
		r.Errors++
		return 0, 0
	}
	n, bytes := 0, int64(0)
	for _, f := range files {
		if _, ok := known[f.UUID]; ok {
			continue
		}
		if now.Sub(f.ModTime) < orphanMinAge {
			continue
		}
		if err := s.Uploads.RemoveFile(f.Name); err != nil {
			s.Log.Warnw("reap: remove orphan", "file", f.Name, "err", err)
			r.Errors++
			continue
		}
		n++
		bytes += f.Size
		s.Log.Infow("reaped orphan file", "file", f.Name, "size", f.Size)
	}
	if n > 0 {
		s.countN(OrphanBoard, MetricReapedFiles, uint64(n), now)
	}
	return n, bytes
}

// RunReaper runs Reap on start and then every interval until done closes.
func (s *Server) RunReaper(interval time.Duration, done <-chan struct{}) {
	if interval <= 0 {
		interval = time.Hour
	}
	t := time.NewTicker(interval)
	defer t.Stop()
	run := func(now time.Time) {
		r := s.Reap(now)
		if r.Threads+r.Posts+r.Files+r.Errors > 0 {
			s.Log.Infow("reap", "threads", r.Threads, "posts", r.Posts, "files", r.Files, "bytes", r.Bytes, "errors", r.Errors)
		}
	}
	run(time.Now())
	for {
		select {
		case <-done:
			return
		case now := <-t.C:
			run(now)
		}
	}
}
