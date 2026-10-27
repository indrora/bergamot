package server

import "github.com/indrora/bergamot/store"

// PostViewForMod renders a post with moderator fields, for the admin UI.
func (s *Server) PostViewForMod(p *store.Post, t *store.Thread) *PostView {
	if p == nil {
		return nil
	}
	return s.postView(p, t, s.resolver(p.Board, p.Thread), true)
}
