package store

import (
	"encoding/json"
	"errors"
	"strings"

	badger "github.com/dgraph-io/badger/v4"
)

// Helpers for the reaper (server/reap.go): find hidden content that is
// old enough to delete for good, and enumerate upload records so files on
// disk without one can be removed.

// ListHiddenThreads returns a board's hidden threads.
func (s *Store) ListHiddenThreads(board string) ([]*Thread, error) {
	all, err := s.ListThreads(board, true)
	if err != nil {
		return nil, err
	}
	var out []*Thread
	for _, t := range all {
		if t.Hidden {
			out = append(out, t)
		}
	}
	return out, nil
}

// ListHiddenReplies returns every hidden non-OP post on a board, across
// all threads. Hidden OPs are left alone: an OP goes with its thread.
func (s *Store) ListHiddenReplies(board string) ([]*Post, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("store closed")
	}
	var out []*Post
	err := s.db.View(func(txn *badger.Txn) error {
		opts := badger.DefaultIteratorOptions
		opts.Prefix = []byte("post:" + board + ":")
		it := txn.NewIterator(opts)
		defer it.Close()
		for it.Rewind(); it.Valid(); it.Next() {
			post := &Post{}
			if err := it.Item().Value(func(b []byte) error { return json.Unmarshal(b, post) }); err != nil {
				return err
			}
			if post.Hidden && post.ID != post.Thread {
				out = append(out, post)
			}
		}
		return nil
	})
	return out, err
}

// Boards returns the name of every board that has at least one thread
// record, whether or not the config still lists it. Sorted.
func (s *Store) Boards() ([]string, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("store closed")
	}
	var out []string
	err := s.db.View(func(txn *badger.Txn) error {
		opts := badger.DefaultIteratorOptions
		opts.PrefetchValues = false
		it := txn.NewIterator(opts)
		defer it.Close()
		prefix := []byte("thread:")
		for it.Seek(prefix); it.ValidForPrefix(prefix); {
			// thread:<board>:<id>
			rest := string(it.Item().Key()[len(prefix):])
			i := strings.IndexByte(rest, ':')
			if i <= 0 {
				it.Next()
				continue
			}
			board := rest[:i]
			out = append(out, board)
			// Skip the rest of this board: ';' sorts right after ':'.
			it.Seek([]byte("thread:" + board + ";"))
		}
		return nil
	})
	return out, err
}

// UploadUUIDs returns the UUID of every upload record.
func (s *Store) UploadUUIDs() (map[string]struct{}, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("store closed")
	}
	out := map[string]struct{}{}
	err := s.db.View(func(txn *badger.Txn) error {
		opts := badger.DefaultIteratorOptions
		opts.Prefix = []byte("upload:")
		opts.PrefetchValues = false
		it := txn.NewIterator(opts)
		defer it.Close()
		for it.Rewind(); it.Valid(); it.Next() {
			out[strings.TrimPrefix(string(it.Item().Key()), "upload:")] = struct{}{}
		}
		return nil
	})
	return out, err
}
