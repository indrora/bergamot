package store

import (
	"bytes"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	badger "github.com/dgraph-io/badger/v4"
)

// Activity counters, bucketed by UTC hour:
//
//	stat:<board>:<metric>:<YYYYMMDDHH>   decimal count
//
// Metrics are free-form short names (the server uses "views", "threads",
// "replies"). Counters only ever go up; callers batch increments in memory
// and hand them over in one AddStats call, so there is no per-request
// write and no transaction conflict storm.

// StatBucket is the resolution counters are stored at.
const StatBucket = time.Hour

const statBucketLayout = "2006010215"

// StatDelta is one increment to apply.
type StatDelta struct {
	Board  string
	Metric string
	Bucket time.Time // truncated to StatBucket, UTC
	N      uint64
}

// StatPoint is one stored counter.
type StatPoint struct {
	Board  string    `json:"board"`
	Metric string    `json:"metric"`
	Bucket time.Time `json:"bucket"`
	N      uint64    `json:"n"`
}

// BucketOf truncates t to the stats resolution, in UTC.
func BucketOf(t time.Time) time.Time {
	return t.UTC().Truncate(StatBucket)
}

func keyStat(board, metric string, bucket time.Time) []byte {
	return []byte("stat:" + board + ":" + metric + ":" + BucketOf(bucket).Format(statBucketLayout))
}

// validStatName keeps board and metric names out of the key separators.
func validStatName(s string) bool {
	return s != "" && !strings.ContainsAny(s, ": \n")
}

// AddStats applies increments in one transaction. Deltas with N == 0 or
// bad names are skipped rather than failing the whole batch.
func (s *Store) AddStats(deltas []StatDelta) error {
	if s == nil || s.db == nil {
		return errors.New("store closed")
	}
	if len(deltas) == 0 {
		return nil
	}
	return s.db.Update(func(txn *badger.Txn) error {
		for _, d := range deltas {
			if d.N == 0 || !validStatName(d.Board) || !validStatName(d.Metric) {
				continue
			}
			key := keyStat(d.Board, d.Metric, d.Bucket)
			var cur uint64
			item, err := txn.Get(key)
			switch {
			case err == nil:
				if err := item.Value(func(v []byte) error {
					n, perr := strconv.ParseUint(string(bytes.TrimSpace(v)), 10, 64)
					if perr != nil {
						return fmt.Errorf("stat %s: bad value %q", key, v)
					}
					cur = n
					return nil
				}); err != nil {
					return err
				}
			case errors.Is(err, badger.ErrKeyNotFound):
				// first increment for this bucket
			default:
				return err
			}
			if err := txn.Set(key, []byte(strconv.FormatUint(cur+d.N, 10))); err != nil {
				return err
			}
		}
		return nil
	})
}

// QueryStats returns every counter for board (or all boards when board is
// "") whose bucket lies in [from, to). Results are in key order: board,
// metric, then time.
func (s *Store) QueryStats(board string, from, to time.Time) ([]StatPoint, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("store closed")
	}
	prefix := []byte("stat:")
	if board != "" {
		if !validStatName(board) {
			return nil, errors.New("bad board name")
		}
		prefix = []byte("stat:" + board + ":")
	}
	from, to = BucketOf(from), BucketOf(to)
	var out []StatPoint
	err := s.db.View(func(txn *badger.Txn) error {
		opts := badger.DefaultIteratorOptions
		opts.Prefix = prefix
		it := txn.NewIterator(opts)
		defer it.Close()
		for it.Rewind(); it.Valid(); it.Next() {
			item := it.Item()
			// stat:<board>:<metric>:<bucket>
			parts := strings.Split(string(item.Key()), ":")
			if len(parts) != 4 {
				continue
			}
			bucket, err := time.ParseInLocation(statBucketLayout, parts[3], time.UTC)
			if err != nil {
				continue
			}
			if bucket.Before(from) || !bucket.Before(to) {
				continue
			}
			p := StatPoint{Board: parts[1], Metric: parts[2], Bucket: bucket}
			if err := item.Value(func(v []byte) error {
				n, perr := strconv.ParseUint(string(bytes.TrimSpace(v)), 10, 64)
				if perr != nil {
					return nil // skip a corrupt counter rather than fail the page
				}
				p.N = n
				return nil
			}); err != nil {
				return err
			}
			out = append(out, p)
		}
		return nil
	})
	return out, err
}
