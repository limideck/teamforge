package server

import (
	"net/http"
	"path/filepath"
	"strconv"
)

// CodeIntelIndex triggers a (re)index of a local directory or repository root.
// It shares the process-wide indexer with the code_index agent tool, so an
// index built here is immediately searchable via the agent and the search API.
//
// POST /api/codeintel/index  { "path": "/abs/repo/root" }
func (s *Server) CodeIntelIndex(w http.ResponseWriter, r *http.Request) {
	if s.codeintel == nil {
		writeError(w, http.StatusServiceUnavailable, "code intelligence is not enabled")
		return
	}
	var body struct {
		Path string `json:"path"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if body.Path == "" {
		writeError(w, http.StatusBadRequest, "path is required")
		return
	}
	abs, err := filepath.Abs(body.Path)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid path")
		return
	}
	if err := s.codeintel.IndexDir(r.Context(), abs); err != nil {
		s.log.WarnContext(r.Context(), "codeintel index failed", "path", abs, "err", err)
		writeError(w, http.StatusInternalServerError, "index failed: "+err.Error())
		return
	}
	h := s.codeintel.Health()
	writeData(w, http.StatusOK, map[string]any{
		"indexed_path":       abs,
		"chunks_indexed":     h.LastIndexTotalChunks,
		"semantic_chunks":    h.LastIndexSemanticCount,
		"index_duration_ms":  h.LastIndexDurationMs,
		"semantic_available": h.LastIndexSemanticCount > 0,
	})
}

// CodeIntelSearch runs hybrid (BM25 + vector) search over the indexed corpus.
//
// GET /api/codeintel/search?q=query&limit=5
func (s *Server) CodeIntelSearch(w http.ResponseWriter, r *http.Request) {
	if s.codeintel == nil {
		writeError(w, http.StatusServiceUnavailable, "code intelligence is not enabled")
		return
	}
	q := r.URL.Query().Get("q")
	if q == "" {
		writeError(w, http.StatusBadRequest, "q (query) is required")
		return
	}
	limit := 5
	if l := r.URL.Query().Get("limit"); l != "" {
		if n, err := strconv.Atoi(l); err == nil && n > 0 {
			limit = n
		}
	}
	chunks, err := s.codeintel.Search(r.Context(), q, limit)
	if err != nil {
		s.log.WarnContext(r.Context(), "codeintel search failed", "query", q, "err", err)
		writeError(w, http.StatusInternalServerError, "search failed: "+err.Error())
		return
	}
	type hit struct {
		Path      string `json:"path"`
		StartLine int    `json:"start_line"`
		Content   string `json:"content"`
	}
	hits := make([]hit, 0, len(chunks))
	for _, c := range chunks {
		hits = append(hits, hit{Path: c.Path, StartLine: c.StartLine, Content: c.Content})
	}
	writeData(w, http.StatusOK, map[string]any{"query": q, "results": hits})
}

// symRef is the JSON shape returned by the code-intel impact endpoint.
type symRef struct {
	Path      string `json:"path"`
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	Signature string `json:"signature,omitempty"`
}

// CodeIntelImpact returns the blast radius of changing a file or symbol.
//
// GET /api/codeintel/impact?path=/abs/file.go[&symbol=path:Name]
func (s *Server) CodeIntelImpact(w http.ResponseWriter, r *http.Request) {
	if s.codeintel == nil {
		writeError(w, http.StatusServiceUnavailable, "code intelligence is not enabled")
		return
	}
	path := r.URL.Query().Get("path")
	if path == "" {
		writeError(w, http.StatusBadRequest, "path is required")
		return
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid path")
		return
	}
	symbolID := r.URL.Query().Get("symbol")

	impacts, err := s.codeintel.ImpactPath(symbolID, abs)
	if err != nil {
		s.log.WarnContext(r.Context(), "codeintel impact failed", "path", abs, "err", err)
		writeError(w, http.StatusNotFound, "impact failed: "+err.Error())
		return
	}
	type impactOut struct {
		Symbol     symRef   `json:"symbol"`
		Upstream   []symRef `json:"upstream"`
		Downstream []symRef `json:"downstream"`
	}
	out := make([]impactOut, 0, len(impacts))
	for _, imp := range impacts {
		up := make([]symRef, 0, len(imp.Upstream))
		for _, u := range imp.Upstream {
			up = append(up, symRef{Path: u.Path, Name: u.Name, Kind: string(u.Kind), Signature: u.Signature})
		}
		down := make([]symRef, 0, len(imp.Downstream))
		for _, d := range imp.Downstream {
			down = append(down, symRef{Path: d.Path, Name: d.Name, Kind: string(d.Kind), Signature: d.Signature})
		}
		out = append(out, impactOut{
			Symbol:     symRef{Path: imp.Changed.Path, Name: imp.Changed.Name, Kind: string(imp.Changed.Kind), Signature: imp.Changed.Signature},
			Upstream:   up,
			Downstream: down,
		})
	}
	writeData(w, http.StatusOK, map[string]any{"path": abs, "impacts": out})
}
