package server

import (
	"testing"
	"time"

	"github.com/indrora/bergamot/config"
)

func TestStatsCountFlushSeries(t *testing.T) {
	s := testServer(t, config.Board{Name: "b"})
	now := time.Date(2026, 10, 27, 12, 30, 0, 0, time.UTC)

	s.countAt("b", MetricViews, now)
	s.countAt("b", MetricViews, now.Add(-time.Hour))
	s.countAt("b", MetricThreads, now.Add(-2*time.Hour))
	s.countAt("b", MetricReplies, now.Add(-2*time.Hour))
	s.countAt("b", MetricReplies, now.Add(-2*time.Hour))
	s.countAt("k", MetricViews, now)                    // another board
	s.countAt("b", MetricViews, now.Add(-30*time.Hour)) // outside a 24h window
	s.countAt("", MetricViews, now)                     // ignored

	if err := s.FlushStats(); err != nil {
		t.Fatal(err)
	}
	if len(s.stats.pending) != 0 {
		t.Fatalf("pending not cleared: %v", s.stats.pending)
	}

	ser, err := s.StatSeries("b", now, 24*time.Hour, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if len(ser.Rows) != 24 {
		t.Fatalf("rows = %d, want 24", len(ser.Rows))
	}
	last := ser.Rows[23]
	if !last.Start.Equal(now.Truncate(time.Hour)) || last.Views != 1 {
		t.Errorf("last row = %+v", last)
	}
	if r := ser.Rows[21]; r.Threads != 1 || r.Replies != 2 {
		t.Errorf("row -2h = %+v", r)
	}
	if ser.Total != (StatRow{Start: ser.From, Views: 2, Threads: 1, Replies: 2}) {
		t.Errorf("total = %+v", ser.Total)
	}

	// All boards, daily step: everything lands in the last two UTC days.
	all, err := s.StatSeries("", now, 7*24*time.Hour, 24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if len(all.Rows) != 7 || all.Total.Views != 4 {
		t.Errorf("all boards daily: rows=%d total=%+v", len(all.Rows), all.Total)
	}
	if all.Rows[6].Views != 3 || all.Rows[5].Views != 1 {
		t.Errorf("daily split: %+v %+v", all.Rows[5], all.Rows[6])
	}

	if _, err := s.StatSeries("b", now, time.Hour, 30*time.Minute); err == nil {
		t.Error("sub-hour step accepted")
	}
}
