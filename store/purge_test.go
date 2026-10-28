package store

import (
	"testing"
	"time"
)

func TestPurgeBoard(t *testing.T) {
	st, err := Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	now := time.Now()

	mk := func(board string, id uint64, up *Upload) {
		t.Helper()
		if err := st.CreateThread(&Thread{ID: id, Board: board, Created: now, Bumped: now},
			&Post{ID: id, Board: board, Thread: id, Created: now, Upload: up}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.NextID("b"); err != nil {
		t.Fatal(err)
	}
	mk("b", 1, &Upload{UUID: "u1", Ext: ".png"})
	if err := st.AddReply(&Post{ID: 2, Board: "b", Thread: 1, Created: now, Hidden: true, Upload: &Upload{UUID: "u2", Ext: ".jpg"}}, true); err != nil {
		t.Fatal(err)
	}
	mk("b", 3, nil)
	mk("k", 1, &Upload{UUID: "uk", Ext: ".png"}) // another board, must survive
	if err := st.AddStats([]StatDelta{{Board: "b", Metric: "views", Bucket: now, N: 5}, {Board: "k", Metric: "views", Bucket: now, N: 1}}); err != nil {
		t.Fatal(err)
	}

	r, ups, err := st.PurgeBoard("b")
	if err != nil {
		t.Fatal(err)
	}
	if r.Threads != 2 || r.Posts != 3 || len(ups) != 2 {
		t.Errorf("result = %+v, uploads = %d", r, len(ups))
	}
	if ths, _ := st.ListThreads("b", true); len(ths) != 0 {
		t.Errorf("b still has %d threads", len(ths))
	}
	if _, err := st.GetUpload("u2"); err != ErrNotFound {
		t.Errorf("upload record u2 survived: %v", err)
	}
	if pts, _ := st.QueryStats("b", now.Add(-time.Hour), now.Add(time.Hour)); len(pts) != 0 {
		t.Errorf("b stats survived: %+v", pts)
	}
	// Numbering restarts for a re-added board.
	if id, _ := st.NextID("b"); id != 1 {
		t.Errorf("next id after purge = %d, want 1", id)
	}
	// The other board is untouched.
	if ths, _ := st.ListThreads("k", true); len(ths) != 1 {
		t.Errorf("k has %d threads", len(ths))
	}
	if _, err := st.GetUpload("uk"); err != nil {
		t.Errorf("uk lost: %v", err)
	}
	if pts, _ := st.QueryStats("k", now.Add(-time.Hour), now.Add(time.Hour)); len(pts) != 1 {
		t.Errorf("k stats = %+v", pts)
	}
	// Purging an empty board is a no-op, not an error.
	if r, _, err := st.PurgeBoard("b"); err != nil || r.Threads != 0 {
		t.Errorf("second purge: %+v %v", r, err)
	}
}
