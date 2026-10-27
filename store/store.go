// Package store wraps Badger with the board data model.
//
// Key layout (see DESIGN.md):
//
//	seq:<board>                 post counter
//	thread:<board>:<id>         Thread
//	post:<board>:<thread>:<id>  Post
//	pid:<board>:<id>            thread id lookup for a post id
//	upload:<uuid>               Upload
//	hashblock:<sha256hex>       HashBlock
//	ban:<ip>                    Ban
//	session:<id>                first-seen timestamp
//	stat:<board>:<metric>:<hr>  activity counter per UTC hour (stats.go)
//
// Numeric IDs are zero-padded to 20 digits so prefix scans are ordered.
package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	badger "github.com/dgraph-io/badger/v4"
)

// ErrNotFound is returned when a record does not exist.
var ErrNotFound = errors.New("not found")

// Store is the database handle.
type Store struct {
	db *badger.DB

	seqMu sync.Mutex
	seqs  map[string]*badger.Sequence
}

// Open opens or creates the database in dir.
func Open(dir string, logger badger.Logger) (*Store, error) {
	opts := badger.DefaultOptions(dir)
	opts.Logger = logger
	// Keep memory use modest; this is meant for small hosts.
	opts.NumMemtables = 2
	opts.NumLevelZeroTables = 2
	opts.NumLevelZeroTablesStall = 4
	opts.MemTableSize = 16 << 20
	opts.ValueLogFileSize = 64 << 20
	opts.IndexCacheSize = 16 << 20
	opts.BlockCacheSize = 16 << 20
	db, err := badger.Open(opts)
	if err != nil {
		return nil, fmt.Errorf("open badger: %w", err)
	}
	return &Store{db: db, seqs: map[string]*badger.Sequence{}}, nil
}

// Close releases sequences and closes the database.
func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	s.seqMu.Lock()
	for _, seq := range s.seqs {
		_ = seq.Release()
	}
	s.seqs = nil
	s.seqMu.Unlock()
	return s.db.Close()
}

// RunGC runs one value-log GC pass. Safe to call periodically.
func (s *Store) RunGC() {
	if s == nil || s.db == nil {
		return
	}
	// Badger returns ErrNoRewrite when nothing was done; ignore it.
	_ = s.db.RunValueLogGC(0.5)
}

// --- key helpers -----------------------------------------------------------

func pad(id uint64) string { return fmt.Sprintf("%020d", id) }

func keyThread(board string, id uint64) []byte {
	return []byte("thread:" + board + ":" + pad(id))
}
func prefixThreads(board string) []byte { return []byte("thread:" + board + ":") }
func keyPost(board string, thread, id uint64) []byte {
	return []byte("post:" + board + ":" + pad(thread) + ":" + pad(id))
}
func prefixPosts(board string, thread uint64) []byte {
	return []byte("post:" + board + ":" + pad(thread) + ":")
}
func keyPID(board string, id uint64) []byte { return []byte("pid:" + board + ":" + pad(id)) }
func keyUpload(uuid string) []byte          { return []byte("upload:" + uuid) }
func keyHashBlock(hash string) []byte       { return []byte("hashblock:" + strings.ToLower(hash)) }
func keyBan(ip string) []byte               { return []byte("ban:" + ip) }
func keySession(id string) []byte           { return []byte("session:" + id) }

var (
	prefixHashBlock = []byte("hashblock:")
	prefixBan       = []byte("ban:")
)

// --- generic get/set -------------------------------------------------------

func getJSON(txn *badger.Txn, key []byte, v any) error {
	item, err := txn.Get(key)
	if errors.Is(err, badger.ErrKeyNotFound) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	return item.Value(func(b []byte) error { return json.Unmarshal(b, v) })
}

func unmarshal(b []byte, v any) error { return json.Unmarshal(b, v) }

func setJSON(txn *badger.Txn, key []byte, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return txn.Set(key, b)
}

// --- sequences -------------------------------------------------------------

// NextID returns the next post number for a board. Numbers start at 1.
func (s *Store) NextID(board string) (uint64, error) {
	s.seqMu.Lock()
	defer s.seqMu.Unlock()
	if s.seqs == nil {
		return 0, errors.New("store closed")
	}
	seq, ok := s.seqs[board]
	if !ok {
		var err error
		seq, err = s.db.GetSequence([]byte("seq:"+board), 16)
		if err != nil {
			return 0, err
		}
		s.seqs[board] = seq
	}
	n, err := seq.Next()
	if err != nil {
		return 0, err
	}
	return n + 1, nil
}

// --- threads ---------------------------------------------------------------

// PutThread writes a thread record.
func (s *Store) PutThread(t *Thread) error {
	if t == nil || t.Board == "" || t.ID == 0 {
		return errors.New("invalid thread")
	}
	return s.db.Update(func(txn *badger.Txn) error {
		return setJSON(txn, keyThread(t.Board, t.ID), t)
	})
}

// GetThread fetches a thread.
func (s *Store) GetThread(board string, id uint64) (*Thread, error) {
	t := &Thread{}
	err := s.db.View(func(txn *badger.Txn) error {
		return getJSON(txn, keyThread(board, id), t)
	})
	if err != nil {
		return nil, err
	}
	return t, nil
}

// ListThreads returns a board's threads ordered sticky-first, then by bump
// time descending. Hidden threads are included only when includeHidden.
func (s *Store) ListThreads(board string, includeHidden bool) ([]*Thread, error) {
	var out []*Thread
	err := s.db.View(func(txn *badger.Txn) error {
		it := txn.NewIterator(badger.DefaultIteratorOptions)
		defer it.Close()
		p := prefixThreads(board)
		for it.Seek(p); it.ValidForPrefix(p); it.Next() {
			t := &Thread{}
			if err := it.Item().Value(func(b []byte) error { return json.Unmarshal(b, t) }); err != nil {
				return err
			}
			if t.Hidden && !includeHidden {
				continue
			}
			out = append(out, t)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Sticky != out[j].Sticky {
			return out[i].Sticky
		}
		return out[i].Bumped.After(out[j].Bumped)
	})
	return out, nil
}

// --- posts -----------------------------------------------------------------

// CreateThread stores the OP post and its thread record atomically.
func (s *Store) CreateThread(t *Thread, op *Post) error {
	if t == nil || op == nil || t.ID != op.ID || t.Board != op.Board {
		return errors.New("thread/op mismatch")
	}
	return s.db.Update(func(txn *badger.Txn) error {
		if err := setJSON(txn, keyThread(t.Board, t.ID), t); err != nil {
			return err
		}
		if err := setJSON(txn, keyPost(op.Board, op.Thread, op.ID), op); err != nil {
			return err
		}
		if err := txn.Set(keyPID(op.Board, op.ID), []byte(strconv.FormatUint(op.Thread, 10))); err != nil {
			return err
		}
		if op.Upload != nil {
			if err := setJSON(txn, keyUpload(op.Upload.UUID), op.Upload); err != nil {
				return err
			}
		}
		return nil
	})
}

// AddReply stores a reply and updates the thread's counters. bump controls
// whether the thread's Bumped time moves.
func (s *Store) AddReply(p *Post, bump bool) error {
	if p == nil || p.Thread == 0 || p.Thread == p.ID {
		return errors.New("invalid reply")
	}
	return s.db.Update(func(txn *badger.Txn) error {
		t := &Thread{}
		if err := getJSON(txn, keyThread(p.Board, p.Thread), t); err != nil {
			return err
		}
		t.Replies++
		if bump {
			t.Bumped = p.Created
		}
		if err := setJSON(txn, keyThread(t.Board, t.ID), t); err != nil {
			return err
		}
		if err := setJSON(txn, keyPost(p.Board, p.Thread, p.ID), p); err != nil {
			return err
		}
		if err := txn.Set(keyPID(p.Board, p.ID), []byte(strconv.FormatUint(p.Thread, 10))); err != nil {
			return err
		}
		if p.Upload != nil {
			if err := setJSON(txn, keyUpload(p.Upload.UUID), p.Upload); err != nil {
				return err
			}
		}
		return nil
	})
}

// PutPost rewrites a post record (used for moderation flags).
func (s *Store) PutPost(p *Post) error {
	if p == nil {
		return errors.New("nil post")
	}
	return s.db.Update(func(txn *badger.Txn) error {
		return setJSON(txn, keyPost(p.Board, p.Thread, p.ID), p)
	})
}

// GetPost fetches a post by board and id, resolving its thread via pid.
func (s *Store) GetPost(board string, id uint64) (*Post, error) {
	p := &Post{}
	err := s.db.View(func(txn *badger.Txn) error {
		tid, err := lookupThread(txn, board, id)
		if err != nil {
			return err
		}
		return getJSON(txn, keyPost(board, tid, id), p)
	})
	if err != nil {
		return nil, err
	}
	return p, nil
}

func lookupThread(txn *badger.Txn, board string, id uint64) (uint64, error) {
	item, err := txn.Get(keyPID(board, id))
	if errors.Is(err, badger.ErrKeyNotFound) {
		return 0, ErrNotFound
	}
	if err != nil {
		return 0, err
	}
	var tid uint64
	err = item.Value(func(b []byte) error {
		var perr error
		tid, perr = strconv.ParseUint(string(b), 10, 64)
		return perr
	})
	return tid, err
}

// ThreadOf returns the thread id containing post id.
func (s *Store) ThreadOf(board string, id uint64) (uint64, error) {
	var tid uint64
	err := s.db.View(func(txn *badger.Txn) error {
		var err error
		tid, err = lookupThread(txn, board, id)
		return err
	})
	return tid, err
}

// ListPosts returns a thread's posts in order, OP first.
func (s *Store) ListPosts(board string, thread uint64, includeHidden bool) ([]*Post, error) {
	var out []*Post
	err := s.db.View(func(txn *badger.Txn) error {
		it := txn.NewIterator(badger.DefaultIteratorOptions)
		defer it.Close()
		p := prefixPosts(board, thread)
		for it.Seek(p); it.ValidForPrefix(p); it.Next() {
			post := &Post{}
			if err := it.Item().Value(func(b []byte) error { return json.Unmarshal(b, post) }); err != nil {
				return err
			}
			if post.Hidden && !includeHidden {
				continue
			}
			out = append(out, post)
		}
		return nil
	})
	return out, err
}

// DeleteThread removes a thread, all its posts, pid entries and upload
// records. It returns the uploads so the caller can remove files.
func (s *Store) DeleteThread(board string, thread uint64) ([]*Upload, error) {
	var uploads []*Upload
	err := s.db.Update(func(txn *badger.Txn) error {
		it := txn.NewIterator(badger.DefaultIteratorOptions)
		defer it.Close()
		p := prefixPosts(board, thread)
		var keys [][]byte
		for it.Seek(p); it.ValidForPrefix(p); it.Next() {
			post := &Post{}
			if err := it.Item().Value(func(b []byte) error { return json.Unmarshal(b, post) }); err != nil {
				return err
			}
			keys = append(keys, it.Item().KeyCopy(nil), keyPID(board, post.ID))
			if post.Upload != nil {
				uploads = append(uploads, post.Upload)
				keys = append(keys, keyUpload(post.Upload.UUID))
			}
		}
		it.Close()
		keys = append(keys, keyThread(board, thread))
		for _, k := range keys {
			if err := txn.Delete(k); err != nil {
				return err
			}
		}
		return nil
	})
	return uploads, err
}

// DeletePost removes a single reply. Deleting an OP must go through
// DeleteThread. Returns the upload, if any, for file cleanup.
func (s *Store) DeletePost(board string, id uint64) (*Upload, error) {
	var up *Upload
	err := s.db.Update(func(txn *badger.Txn) error {
		tid, err := lookupThread(txn, board, id)
		if err != nil {
			return err
		}
		if tid == id {
			return errors.New("cannot delete an OP; delete the thread")
		}
		post := &Post{}
		if err := getJSON(txn, keyPost(board, tid, id), post); err != nil {
			return err
		}
		t := &Thread{}
		if err := getJSON(txn, keyThread(board, tid), t); err == nil {
			if t.Replies > 0 {
				t.Replies--
			}
			if err := setJSON(txn, keyThread(board, tid), t); err != nil {
				return err
			}
		}
		if post.Upload != nil {
			up = post.Upload
			if err := txn.Delete(keyUpload(post.Upload.UUID)); err != nil {
				return err
			}
		}
		if err := txn.Delete(keyPost(board, tid, id)); err != nil {
			return err
		}
		return txn.Delete(keyPID(board, id))
	})
	return up, err
}

// --- uploads ---------------------------------------------------------------

// GetUpload fetches upload metadata by UUID.
func (s *Store) GetUpload(uuid string) (*Upload, error) {
	u := &Upload{}
	err := s.db.View(func(txn *badger.Txn) error { return getJSON(txn, keyUpload(uuid), u) })
	if err != nil {
		return nil, err
	}
	return u, nil
}

// --- hash blocklist --------------------------------------------------------

// IsHashBlocked reports whether a SHA-256 hex hash is blocklisted.
func (s *Store) IsHashBlocked(hash string) (bool, error) {
	err := s.db.View(func(txn *badger.Txn) error {
		_, err := txn.Get(keyHashBlock(hash))
		return err
	})
	if errors.Is(err, badger.ErrKeyNotFound) {
		return false, nil
	}
	return err == nil, err
}

// PutHashBlock adds a hash to the blocklist.
func (s *Store) PutHashBlock(h *HashBlock) error {
	if h == nil || len(h.Hash) != 64 {
		return errors.New("hash must be 64 hex chars")
	}
	h.Hash = strings.ToLower(h.Hash)
	return s.db.Update(func(txn *badger.Txn) error { return setJSON(txn, keyHashBlock(h.Hash), h) })
}

// DeleteHashBlock removes a hash from the blocklist.
func (s *Store) DeleteHashBlock(hash string) error {
	return s.db.Update(func(txn *badger.Txn) error { return txn.Delete(keyHashBlock(hash)) })
}

// ListHashBlocks returns all blocklist entries.
func (s *Store) ListHashBlocks() ([]*HashBlock, error) {
	var out []*HashBlock
	err := s.db.View(func(txn *badger.Txn) error {
		it := txn.NewIterator(badger.DefaultIteratorOptions)
		defer it.Close()
		for it.Seek(prefixHashBlock); it.ValidForPrefix(prefixHashBlock); it.Next() {
			h := &HashBlock{}
			if err := it.Item().Value(func(b []byte) error { return json.Unmarshal(b, h) }); err != nil {
				return err
			}
			out = append(out, h)
		}
		return nil
	})
	return out, err
}

// --- bans ------------------------------------------------------------------

// GetBan returns the ban for an IP, or ErrNotFound.
func (s *Store) GetBan(ip string) (*Ban, error) {
	b := &Ban{}
	err := s.db.View(func(txn *badger.Txn) error { return getJSON(txn, keyBan(ip), b) })
	if err != nil {
		return nil, err
	}
	return b, nil
}

// PutBan writes a ban. IP may be a single address or a CIDR range; it is
// normalised before storage.
func (s *Store) PutBan(b *Ban) error {
	if b == nil {
		return errors.New("nil ban")
	}
	target, err := NormalizeBanTarget(b.IP)
	if err != nil {
		return err
	}
	b.IP = target
	return s.db.Update(func(txn *badger.Txn) error { return setJSON(txn, keyBan(b.IP), b) })
}

// DeleteBan lifts a ban on an IP or range.
func (s *Store) DeleteBan(ip string) error {
	target, err := NormalizeBanTarget(ip)
	if err != nil {
		return err
	}
	return s.db.Update(func(txn *badger.Txn) error { return txn.Delete(keyBan(target)) })
}

// ListBans returns all bans, expired ones included.
func (s *Store) ListBans() ([]*Ban, error) {
	var out []*Ban
	err := s.db.View(func(txn *badger.Txn) error {
		it := txn.NewIterator(badger.DefaultIteratorOptions)
		defer it.Close()
		for it.Seek(prefixBan); it.ValidForPrefix(prefixBan); it.Next() {
			b := &Ban{}
			if err := it.Item().Value(func(v []byte) error { return json.Unmarshal(v, b) }); err != nil {
				return err
			}
			out = append(out, b)
		}
		return nil
	})
	return out, err
}

// --- sessions --------------------------------------------------------------

// TouchSession records a session id's first-seen time if new.
func (s *Store) TouchSession(id string, now time.Time) error {
	if id == "" {
		return nil
	}
	return s.db.Update(func(txn *badger.Txn) error {
		if _, err := txn.Get(keySession(id)); err == nil {
			return nil
		}
		return txn.Set(keySession(id), []byte(now.UTC().Format(time.RFC3339)))
	})
}
