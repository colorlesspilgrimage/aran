package server

import (
	"net/http"

	"github.com/colorlesspilgrimage/aran/internal/types"
)

// --- unmatched inbound queue ---

func (s *Server) handleListUnmatchedInbound(w http.ResponseWriter, r *http.Request) {
	_, repo, _, ok := s.orgForRead(w, r)
	if !ok {
		return
	}
	ext, ok := s.requireExt(w, repo)
	if !ok {
		return
	}
	limit := parseIntQuery(r, "limit", 50)
	rows, err := ext.ListUnmatchedInbound(r.Context(), limit)
	if err != nil {
		s.fail(w, err)
		return
	}
	if rows == nil {
		rows = []types.UnmatchedInbound{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"unmatched": rows})
}

func (s *Server) handleDeleteUnmatchedInbound(w http.ResponseWriter, r *http.Request) {
	_, repo, _, ok := s.orgForWrite(w, r)
	if !ok {
		return
	}
	ext, ok := s.requireExt(w, repo)
	if !ok {
		return
	}
	if err := ext.DeleteUnmatchedInbound(r.Context(), r.PathValue("id")); err != nil {
		s.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
