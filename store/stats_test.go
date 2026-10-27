package store

import (
	"testing"
	"time"
)

func TestStatsAddAndQuery(t *testing.T) {
	st, err := Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	h0 := time.Date(2026, 10, 27, 12, 0, 0, 0, time.UTC)
	h1 := h0.Add(time.Hour)
	deltas := []StatDelta{
		{Board: "b", Metric: "views", Bucket: h0.Add(17 * time.Minute), N: 3},
		{Board: "b", Metric: "views", Bucket: h0, N: 2}, // same bucket, adds up
		{Board: "b", Metric: "replies", Bucket: h1, N: 1},
		{Board: "k", Metric: "views", Bucket: h1, N: 5},
		{Board: "b", Metric: "views", Bucket: h1, N: 0},      // skipped
		{Board: "x:y", Metric: "views", Bucket: h1, N: 1},    // bad name, skipped
		{Board: "b", Metric: "bad metric", Bucket: h1, N: 1}, // bad name, skipped
	}
	if err := st.AddStats(deltas); err != nil {
		t.Fatal(err)
	}
	// A second batch must accumulate, not overwrite.
	if err := st.AddStats([]StatDelta{{Board: "b", Metric: "views", Bucket: h0, N: 1}}); err != nil {
		t.Fatal(err)
	}

	got, err := st.QueryStats("b", h0, h1.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]uint64{"replies@13": 1, "views@12": 6}
	if len(got) != len(want) {
		t.Fatalf("got %d points, want %d: %+v", len(got), len(want), got)
	}
	for _, p := range got {
		k := p.Metric + "@" + p.Bucket.Format("15")
		if want[k] != p.N {
			t.Errorf("%s = %d, want %d", k, p.N, want[k])
		}
	}

	// Range is half-open: [from, to).
	got, err = st.QueryStats("b", h0, h1)
	if err != nil || len(got) != 1 || got[0].Metric != "views" {
		t.Fatalf("half-open range: %+v %v", got, err)
	}

	// Empty board means every board.
	got, err = st.QueryStats("", h0, h1.Add(time.Hour))
	if err != nil || len(got) != 3 {
		t.Fatalf("all boards: %+v %v", got, err)
	}

	if _, err := st.QueryStats("a:b", h0, h1); err == nil {
		t.Error("bad board name accepted")
	}
}
