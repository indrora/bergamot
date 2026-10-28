package server

import (
	"time"
)

// Prune hides threads that have expired or fallen off the last page. It is
// safe to call repeatedly; the pruner goroutine calls it on a timer.
func (s *Server) Prune(now time.Time) {
	cfg := s.Cfg.Get()
	for i := range cfg.Boards {
		b := &cfg.Boards[i]
		threads, err := s.Store.ListThreads(b.Name, false)
		if err != nil {
			s.Log.Errorw("prune: list threads", "board", b.Name, "err", err)
			continue
		}
		limit := b.Pages * b.ThreadsPerPage
		pos := 0 // position among non-sticky threads
		for _, t := range threads {
			if t.Sticky {
				continue
			}
			pos++
			age := now.Sub(t.Bumped)
			reason := ""
			switch {
			case isExpired(b, t, now):
				reason = "expired"
			case pos > limit && age > b.Grace:
				reason = "pruned"
			}
			if reason == "" {
				continue
			}
			t.Hidden = true
			t.HiddenAt = now
			t.HiddenReason = reason + " " + now.UTC().Format(time.RFC3339)
			if err := s.Store.PutThread(t); err != nil {
				s.Log.Errorw("prune: hide thread", "board", b.Name, "thread", t.ID, "err", err)
				continue
			}
			s.Log.Infow("thread hidden", "board", b.Name, "thread", t.ID, "reason", reason)
		}
	}
}

// RunPruner calls Prune every interval until done is closed.
func (s *Server) RunPruner(interval time.Duration, done <-chan struct{}) {
	if interval <= 0 {
		interval = time.Minute
	}
	t := time.NewTicker(interval)
	defer t.Stop()
	s.Prune(time.Now())
	for {
		select {
		case <-done:
			return
		case now := <-t.C:
			s.Prune(now)
			s.Store.RunGC()
		}
	}
}
