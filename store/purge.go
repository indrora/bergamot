package store

import (
	"fmt"

	badger "github.com/dgraph-io/badger/v4"
)

// PurgeResult counts what PurgeBoard removed.
type PurgeResult struct {
	Threads int
	Posts   int // OPs and replies
	Keys    int // leftover keys swept by prefix (ids, stats, sequence)
}

// PurgeBoard deletes everything the store holds for a board: threads,
// posts, post-id mappings, the id sequence and the activity stats. It
// returns the upload records so the caller can remove the files; the
// records themselves are deleted here. Threads go one transaction at a
// time, so a crash midway leaves a partially emptied board rather than a
// half-written transaction, and a second call finishes the job.
func (s *Store) PurgeBoard(board string) (PurgeResult, []*Upload, error) {
	var r PurgeResult
	if s == nil || s.db == nil {
		return r, nil, fmt.Errorf("store closed")
	}
	if board == "" {
		return r, nil, fmt.Errorf("purge: empty board name")
	}
	threads, err := s.ListThreads(board, true)
	if err != nil {
		return r, nil, err
	}
	var uploads []*Upload
	for _, t := range threads {
		ups, err := s.DeleteThread(board, t.ID)
		if err != nil {
			return r, uploads, fmt.Errorf("purge thread %d: %w", t.ID, err)
		}
		r.Threads++
		r.Posts += t.Replies + 1
		uploads = append(uploads, ups...)
	}

	// Release the in-memory sequence before its key goes, so a re-added
	// board starts numbering from 1 instead of the old lease.
	s.seqMu.Lock()
	if seq, ok := s.seqs[board]; ok {
		_ = seq.Release()
		delete(s.seqs, board)
	}
	s.seqMu.Unlock()

	// Sweep anything a thread deletion could not reach: orphaned post or
	// id keys from earlier crashes, stat rows, and the sequence itself.
	for _, p := range [][]byte{
		prefixThreads(board),
		[]byte("post:" + board + ":"),
		[]byte("pid:" + board + ":"),
		[]byte("stat:" + board + ":"),
		[]byte("seq:" + board),
	} {
		n, err := s.deletePrefix(p)
		r.Keys += n
		if err != nil {
			return r, uploads, err
		}
	}
	return r, uploads, nil
}

// deletePrefix removes every key under p in batches and returns the count.
func (s *Store) deletePrefix(p []byte) (int, error) {
	var keys [][]byte
	err := s.db.View(func(txn *badger.Txn) error {
		opts := badger.DefaultIteratorOptions
		opts.PrefetchValues = false
		it := txn.NewIterator(opts)
		defer it.Close()
		for it.Seek(p); it.ValidForPrefix(p); it.Next() {
			keys = append(keys, it.Item().KeyCopy(nil))
		}
		return nil
	})
	if err != nil || len(keys) == 0 {
		return 0, err
	}
	wb := s.db.NewWriteBatch()
	defer wb.Cancel()
	for _, k := range keys {
		if err := wb.Delete(k); err != nil {
			return 0, err
		}
	}
	if err := wb.Flush(); err != nil {
		return 0, err
	}
	return len(keys), nil
}
