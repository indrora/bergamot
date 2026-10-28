package server

import (
	"github.com/indrora/bergamot/store"
)

// PurgeBoard deletes a removed board's content from the store and its
// upload files from disk. It is meant to run after the board has left
// the config, so nothing can post to it meanwhile. Files that fail to
// delete are logged and left for the orphan sweep; the records are gone
// either way.
func (s *Server) PurgeBoard(name string) (store.PurgeResult, int, error) {
	r, ups, err := s.Store.PurgeBoard(name)
	if err != nil {
		s.Log.Errorw("purge board", "board", name, "err", err, "partial", r)
		return r, 0, err
	}
	files := 0
	if s.Uploads != nil {
		for _, up := range ups {
			if up == nil {
				continue
			}
			if err := s.Uploads.Remove(up); err != nil {
				s.Log.Warnw("purge: remove file", "board", name, "uuid", up.UUID, "err", err)
				continue
			}
			files++
		}
	}
	s.Log.Infow("board purged", "board", name, "threads", r.Threads, "posts", r.Posts, "files", files, "keys", r.Keys)
	return r, files, nil
}
