// Package retriever defines a unified retrieval abstraction so that code
// search, knowledge (recally) search, and long-term memory search can be
// queried through a single interface and combined in a federated searcher.
package retriever

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/limideck/teamforge/internal/codeintel"
	"github.com/limideck/teamforge/internal/memory"
	"github.com/limideck/teamforge/internal/recally"
)

// Corpus is the opaque index input for a Retriever. Each implementation
// interprets it according to its backing store: codeintel accepts
// []codeintel.Chunk, while recally and memory maintain their indexes
// automatically on write and treat Corpus as a no-op.
type Corpus = any

// Hit is the unified retrieval result. Required fields identify and describe
// the match; optional fields are populated only when the backing store
// provides them. Raw preserves the original record so callers can fetch full
// content when needed (recally bodies and memory snippets are truncated).
type Hit struct {
	ID         string    `json:"id"`
	Kind       string    `json:"kind"` // "code" | "article" | "message" | "summary"
	Title      string    `json:"title"`
	Content    string    `json:"content"`
	URL        string    `json:"url,omitempty"`
	Path       string    `json:"path,omitempty"`
	Source     string    `json:"source,omitempty"`
	Score      float64   `json:"score,omitempty"`
	OccurredAt time.Time `json:"occurred_at,omitempty"`
	Raw        any       `json:"-"`
}

// Retriever indexes and searches a single corpus.
type Retriever interface {
	// Kind returns the corpus identifier ("code", "article", "memory").
	Kind() string
	// Index (re)builds the backing index. Implementations that index
	// automatically on write treat this as a no-op.
	Index(ctx context.Context, corpus Corpus) error
	// Search returns up to n hits most relevant to query.
	Search(ctx context.Context, query string, n int) ([]Hit, error)
}

// ---------------------------------------------------------------------------
// Code retriever
// ---------------------------------------------------------------------------

// CodeRetriever adapts codeintel.HybridSearcher to the Retriever interface.
type CodeRetriever struct {
	searcher *codeintel.HybridSearcher
}

// NewCodeRetriever wraps an existing hybrid searcher.
func NewCodeRetriever(s *codeintel.HybridSearcher) *CodeRetriever {
	return &CodeRetriever{searcher: s}
}

func (r *CodeRetriever) Kind() string { return "code" }

func (r *CodeRetriever) Index(ctx context.Context, corpus Corpus) error {
	chunks, ok := corpus.([]codeintel.Chunk)
	if !ok {
		return fmt.Errorf("code retriever: expected []codeintel.Chunk, got %T", corpus)
	}
	return r.searcher.Index(ctx, chunks)
}

func (r *CodeRetriever) Search(ctx context.Context, query string, n int) ([]Hit, error) {
	chunks, err := r.searcher.Search(ctx, query, n)
	if err != nil {
		return nil, err
	}
	hits := make([]Hit, 0, len(chunks))
	for i, c := range chunks {
		score := 0.0
		if len(chunks) > 1 {
			score = 1.0 / float64(i+1)
		}
		hits = append(hits, Hit{
			ID:      strconv.FormatUint(c.ID, 10),
			Kind:    "code",
			Title:   c.Path,
			Content: c.Content,
			Path:    c.Path,
			Score:   score,
			Raw:     &c,
		})
	}
	return hits, nil
}

// ---------------------------------------------------------------------------
// Recally (knowledge) retriever
// ---------------------------------------------------------------------------

// UserIDResolver extracts the user ID from the call context. Recally search
// is scoped per user, so a user ID is required.
type UserIDResolver func(ctx context.Context) (string, bool)

// RecallyRetriever adapts recally.Service to the Retriever interface. The
// recally index is maintained automatically by the database on write, so
// Index is a no-op.
type RecallyRetriever struct {
	svc    *recally.Service
	userID UserIDResolver
}

// NewRecallyRetriever wraps a recally service, resolving the user ID per call.
func NewRecallyRetriever(svc *recally.Service, userID UserIDResolver) *RecallyRetriever {
	return &RecallyRetriever{svc: svc, userID: userID}
}

func (r *RecallyRetriever) Kind() string { return "article" }

func (r *RecallyRetriever) Index(_ context.Context, _ Corpus) error { return nil }

func (r *RecallyRetriever) Search(ctx context.Context, query string, n int) ([]Hit, error) {
	uid, ok := r.userID(ctx)
	if !ok {
		return nil, fmt.Errorf("recally retriever: no user id in context")
	}
	articles, err := r.svc.Store().SearchArticles(ctx, uid, query, n)
	if err != nil {
		return nil, err
	}
	hits := make([]Hit, 0, len(articles))
	for i, a := range articles {
		score := 0.0
		if len(articles) > 1 {
			score = 1.0 / float64(i+1)
		}
		hits = append(hits, Hit{
			ID:         a.ID,
			Kind:       "article",
			Title:      a.Title,
			Content:    a.Summary,
			URL:        a.URL,
			Source:     string(a.SourceType),
			Score:      score,
			OccurredAt: occurredOrSaved(a.PublishedAt, a.SavedAt),
			Raw:        &a,
		})
	}
	return hits, nil
}

func occurredOrSaved(published *time.Time, saved time.Time) time.Time {
	if published != nil {
		return *published
	}
	return saved
}

// ---------------------------------------------------------------------------
// Memory retriever
// ---------------------------------------------------------------------------

// SessionResolver extracts the memory Session from the call context, falling
// back to the default session when none is present. Memory search is always
// scoped to (user_id, agent_id), so a session is required.
type SessionResolver func(ctx context.Context) (memory.Session, bool)

// MemoryRetriever adapts memory.Searcher to the Retriever interface. The
// memory index is maintained automatically on message append, so Index is a
// no-op.
type MemoryRetriever struct {
	searcher memory.Searcher
	resolve  SessionResolver
}

// NewMemoryRetriever wraps a memory searcher with a session resolver.
func NewMemoryRetriever(s memory.Searcher, resolve SessionResolver) *MemoryRetriever {
	return &MemoryRetriever{searcher: s, resolve: resolve}
}

func (r *MemoryRetriever) Kind() string { return "memory" }

func (r *MemoryRetriever) Index(_ context.Context, _ Corpus) error { return nil }

func (r *MemoryRetriever) Search(ctx context.Context, query string, n int) ([]Hit, error) {
	session, ok := r.resolve(ctx)
	if !ok {
		return nil, fmt.Errorf("memory retriever: no session in context")
	}
	results, err := r.searcher.Search(ctx, session, memory.SearchQuery{Text: query, Limit: n})
	if err != nil {
		return nil, err
	}
	hits := make([]Hit, 0, len(results))
	for _, res := range results {
		hits = append(hits, Hit{
			ID:         res.SourceType + "/" + res.SourceID,
			Kind:       res.SourceType,
			Content:    res.Content,
			Source:     res.ConversationTitle,
			Score:      res.Score,
			OccurredAt: res.OccurredAt,
			Raw:        &res,
		})
	}
	return hits, nil
}

// ---------------------------------------------------------------------------
// Federated retriever
// ---------------------------------------------------------------------------

// MultiRetriever combines several retrievers behind one interface. Search fans
// out to every backend and merges the hits; Index is forwarded to every
// backend that accepts the corpus.
type MultiRetriever struct {
	retrievers []Retriever
}

// NewMultiRetriever builds a federated retriever from the given backends.
func NewMultiRetriever(rs ...Retriever) *MultiRetriever {
	return &MultiRetriever{retrievers: rs}
}

func (m *MultiRetriever) Kind() string { return "multi" }

func (m *MultiRetriever) Index(ctx context.Context, corpus Corpus) error {
	var firstErr error
	for _, r := range m.retrievers {
		if err := r.Index(ctx, corpus); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

func (m *MultiRetriever) Search(ctx context.Context, query string, n int) ([]Hit, error) {
	var (
		merged   []Hit
		firstErr error
	)
	for _, r := range m.retrievers {
		hits, err := r.Search(ctx, query, n)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		merged = append(merged, hits...)
	}
	if len(merged) == 0 && firstErr != nil {
		return nil, firstErr
	}
	return merged, nil
}
