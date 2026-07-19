package codeintel

import (
	"context"
	"fmt"
	"sync"

	"github.com/pgvector/pgvector-go"

	"github.com/limideck/teamforge/internal/embedding"
)

// TeamForgeEmbedder adapts TeamForge's embedding.Service to the codeintel.Embedder
// interface. It reuses TeamForge's provider chain (API + local fallback, privacy
// gating) so code-intelligence embeddings share the same configuration and
// vector space as the rest of the platform.
//
// During the integration phase this is the bridge that lets Huginn's hybrid
// search engine consume vectors produced by TeamForge's embedding pipeline.
type TeamForgeEmbedder struct {
	svc *embedding.Service
	dim int32

	mu        sync.Mutex
	lastSpace string // vector-space key from the most recent embed (model@dim)
}

// NewTeamForgeEmbedder wraps a TeamForge embedding.Service. The service may be nil in
// which case the embedder reports as unavailable and callers should fall back to
// BM25-only search.
func NewTeamForgeEmbedder(svc *embedding.Service) *TeamForgeEmbedder {
	return &TeamForgeEmbedder{svc: svc}
}

// Embed produces a vector for the given text by delegating to TeamForge's
// embedding.Service.EmbedQuery.
func (e *TeamForgeEmbedder) Embed(ctx context.Context, text string) ([]float32, error) {
	if e.svc == nil {
		return nil, fmt.Errorf("codeintel: stella embedder not configured")
	}
	vec, space, err := e.svc.EmbedQuery(ctx, text)
	if err != nil {
		return nil, fmt.Errorf("codeintel: embed query: %w", err)
	}
	out := vec.Slice()
	if len(out) > 0 {
		e.dim = int32(len(out))
	}
	if space != "" {
		e.mu.Lock()
		e.lastSpace = space
		e.mu.Unlock()
	}
	return out, nil
}

// Dimensions returns the dimensionality observed from the most recent embedding.
func (e *TeamForgeEmbedder) Dimensions() int {
	return int(e.dim)
}

// Model returns the vector-space key (model@dim) recorded from the most recent
// embed, used as the model column when persisting to the store.
func (e *TeamForgeEmbedder) Model() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.lastSpace
}

var _ Embedder = (*TeamForgeEmbedder)(nil)

// ensure pgvector import is used (Slice() returns []float32, but keep the type
// reference explicit for readers inspecting the adapter boundary).
var _ = pgvector.Vector{}
