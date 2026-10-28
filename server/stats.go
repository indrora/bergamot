package server

import (
	"errors"
	"sync"
	"time"

	"github.com/indrora/bergamot/store"
)

// Activity statistics: page views, new threads and new replies per board,
// bucketed by hour in the store. Handlers call Count, which only touches
// an in-memory map; RunStatsFlusher hands the accumulated deltas to the
// store every few seconds. A crash loses at most one interval of counts,
// which is fine for a dashboard.

// Metric names as stored.
const (
	MetricViews       = "views"
	MetricThreads     = "threads"
	MetricReplies     = "replies"
	MetricReapedPosts = "reaped_posts" // posts deleted for good by the reaper
	MetricReapedFiles = "reaped_files" // upload files removed by the reaper
)

type statKey struct {
	board, metric string
	bucket        time.Time
}

// statsCollector is the pending-counter map. Its zero value is ready.
type statsCollector struct {
	mu      sync.Mutex
	pending map[statKey]uint64
}

// Count records one event for board/metric in the current hour bucket.
func (s *Server) Count(board, metric string) {
	s.countAt(board, metric, time.Now())
}

func (s *Server) countAt(board, metric string, at time.Time) {
	s.countN(board, metric, 1, at)
}

// countN records n events at once (the reaper deletes in batches).
func (s *Server) countN(board, metric string, n uint64, at time.Time) {
	if board == "" || metric == "" || n == 0 {
		return
	}
	k := statKey{board: board, metric: metric, bucket: store.BucketOf(at)}
	s.stats.mu.Lock()
	if s.stats.pending == nil {
		s.stats.pending = map[statKey]uint64{}
	}
	s.stats.pending[k] += n
	s.stats.mu.Unlock()
}

// FlushStats writes the pending counters to the store. On failure the
// counts are put back so the next flush retries them.
func (s *Server) FlushStats() error {
	s.stats.mu.Lock()
	pending := s.stats.pending
	s.stats.pending = nil
	s.stats.mu.Unlock()
	if len(pending) == 0 {
		return nil
	}
	if s.Store == nil {
		return errors.New("no store")
	}
	deltas := make([]store.StatDelta, 0, len(pending))
	for k, n := range pending {
		deltas = append(deltas, store.StatDelta{Board: k.board, Metric: k.metric, Bucket: k.bucket, N: n})
	}
	if err := s.Store.AddStats(deltas); err != nil {
		s.stats.mu.Lock()
		if s.stats.pending == nil {
			s.stats.pending = map[statKey]uint64{}
		}
		for k, n := range pending {
			s.stats.pending[k] += n
		}
		s.stats.mu.Unlock()
		return err
	}
	return nil
}

// RunStatsFlusher flushes every interval until done is closed. The caller
// does the final flush after shutdown so it can order it before closing
// the store.
func (s *Server) RunStatsFlusher(interval time.Duration, done <-chan struct{}) {
	if interval <= 0 {
		interval = 10 * time.Second
	}
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-done:
			return
		case <-t.C:
			if err := s.FlushStats(); err != nil && s.Log != nil {
				s.Log.Errorw("stats flush", "err", err)
			}
		}
	}
}

// --- series for the dashboard ---------------------------------------------

// StatRow is one time step of the series.
type StatRow struct {
	Start       time.Time `json:"start"`
	Views       uint64    `json:"views"`
	Threads     uint64    `json:"threads"`
	Replies     uint64    `json:"replies"`
	ReapedPosts uint64    `json:"reaped_posts"`
	ReapedFiles uint64    `json:"reaped_files"`
}

// StatSeries is a zero-filled, evenly stepped view of the counters.
type StatSeries struct {
	Board string        `json:"board,omitempty"` // "" means every board
	From  time.Time     `json:"from"`
	To    time.Time     `json:"to"`
	Step  time.Duration `json:"-"`
	Rows  []StatRow     `json:"rows"`
	Total StatRow       `json:"total"`
}

// StatSeries flushes pending counts and builds the series covering the
// last span ending at now, with one row per step. step must be a whole
// number of hours; from/to are aligned to it in UTC so daily rows are
// UTC days. The row containing now is included, so it is partial.
func (s *Server) StatSeries(board string, now time.Time, span, step time.Duration) (*StatSeries, error) {
	if step < store.StatBucket || step%store.StatBucket != 0 {
		return nil, errors.New("step must be a multiple of an hour")
	}
	if span < step {
		span = step
	}
	if err := s.FlushStats(); err != nil {
		return nil, err
	}
	to := now.UTC().Truncate(step).Add(step)
	from := to.Add(-span)
	n := int(span / step)
	series := &StatSeries{Board: board, From: from, To: to, Step: step, Rows: make([]StatRow, n)}
	for i := range series.Rows {
		series.Rows[i].Start = from.Add(time.Duration(i) * step)
	}
	points, err := s.Store.QueryStats(board, from, to)
	if err != nil {
		return nil, err
	}
	for _, p := range points {
		i := int(p.Bucket.Sub(from) / step)
		if i < 0 || i >= n {
			continue
		}
		row := &series.Rows[i]
		switch p.Metric {
		case MetricViews:
			row.Views += p.N
			series.Total.Views += p.N
		case MetricThreads:
			row.Threads += p.N
			series.Total.Threads += p.N
		case MetricReplies:
			row.Replies += p.N
			series.Total.Replies += p.N
		case MetricReapedPosts:
			row.ReapedPosts += p.N
			series.Total.ReapedPosts += p.N
		case MetricReapedFiles:
			row.ReapedFiles += p.N
			series.Total.ReapedFiles += p.N
		}
	}
	series.Total.Start = from
	return series, nil
}
