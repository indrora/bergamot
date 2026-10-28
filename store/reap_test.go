package store

import (
	"testing"
	"time"
)

func TestReapHelpers(t *testing.T) {
	st, err := Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	now := time.Now()

	// Thread 1: visible, with a hidden reply carrying an upload.
	op := &Post{ID: 1, Board: "b", Thread: 1, Created: now, Upload: &Upload{UUID: "u-op", Ext: ".png"}}
	if err := st.CreateThread(&Thread{ID: 1, Board: "b", Created: now, Bumped: now}, op); err != nil {
		t.Fatal(err)
	}
	if err := st.AddReply(&Post{ID: 2, Board: "b", Thread: 1, Created: now, Hidden: true, Upload: &Upload{UUID: "u-reply", Ext: ".jpg"}}, true); err != nil {
		t.Fatal(err)
	}
	if err := st.AddReply(&Post{ID: 3, Board: "b", Thread: 1, Created: now}, true); err != nil {
		t.Fatal(err)
	}
	// Thread 4: hidden, OP also flagged hidden (must not be listed as a reply).
	if err := st.CreateThread(&Thread{ID: 4, Board: "b", Created: now, Bumped: now, Hidden: true},
		&Post{ID: 4, Board: "b", Thread: 4, Created: now, Hidden: true}); err != nil {
		t.Fatal(err)
	}

	ht, err := st.ListHiddenThreads("b")
	if err != nil || len(ht) != 1 || ht[0].ID != 4 {
		t.Fatalf("hidden threads: %+v %v", ht, err)
	}
	hr, err := st.ListHiddenReplies("b")
	if err != nil || len(hr) != 1 || hr[0].ID != 2 {
		t.Fatalf("hidden replies: %+v %v", hr, err)
	}
	ids, err := st.UploadUUIDs()
	if err != nil || len(ids) != 2 {
		t.Fatalf("upload uuids: %v %v", ids, err)
	}
	if _, ok := ids["u-reply"]; !ok {
		t.Error("u-reply missing")
	}
	// Deleting the reply drops its upload record.
	if _, err := st.DeletePost("b", 2); err != nil {
		t.Fatal(err)
	}
	ids, _ = st.UploadUUIDs()
	if _, ok := ids["u-reply"]; ok || len(ids) != 1 {
		t.Errorf("after delete: %v", ids)
	}
}

func TestBoards(t *testing.T) {
	st, err := Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	now := time.Now()
	for _, b := range []string{"zed", "a", "zed", "m-1"} {
		id, _ := st.NextID(b)
		if err := st.CreateThread(&Thread{ID: id, Board: b, Created: now, Bumped: now}, &Post{ID: id, Board: b, Thread: id, Created: now}); err != nil {
			t.Fatal(err)
		}
	}
	got, err := st.Boards()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[0] != "a" || got[1] != "m-1" || got[2] != "zed" {
		t.Errorf("Boards = %v", got)
	}
}
