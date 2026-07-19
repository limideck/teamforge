package retriever

import (
	"context"
	"testing"

	"github.com/limideck/teamforge/internal/codeintel"
)

func TestCodeRetrieverSearch(t *testing.T) {
	idx := codeintel.NewIndexer(nil) // BM25-only, no embedder
	if err := idx.IndexDir(context.Background(), "."); err != nil {
		t.Fatalf("index: %v", err)
	}
	r := NewCodeRetriever(idx.Searcher())
	if r.Kind() != "code" {
		t.Fatalf("kind = %q, want code", r.Kind())
	}
	hits, err := r.Search(context.Background(), "Retriever", 5)
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if len(hits) == 0 {
		t.Fatal("expected at least one hit for 'Retriever'")
	}
	for _, h := range hits {
		if h.Kind != "code" || h.ID == "" || h.Content == "" {
			t.Fatalf("malformed hit: %+v", h)
		}
		if h.Raw == nil {
			t.Fatal("Raw should carry the original chunk")
		}
	}
}

func TestMultiRetrieverMerge(t *testing.T) {
	fakeA := &fakeRetriever{kind: "a", hits: []Hit{{ID: "1", Kind: "a", Content: "x"}}}
	fakeB := &fakeRetriever{kind: "b", hits: []Hit{{ID: "2", Kind: "b", Content: "y"}}}
	m := NewMultiRetriever(fakeA, fakeB)
	if m.Kind() != "multi" {
		t.Fatalf("kind = %q, want multi", m.Kind())
	}
	hits, err := m.Search(context.Background(), "q", 10)
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if len(hits) != 2 {
		t.Fatalf("merged hits = %d, want 2", len(hits))
	}
	if err := m.Index(context.Background(), nil); err != nil {
		t.Fatalf("index: %v", err)
	}
}

func TestMultiRetrieverPartialFailure(t *testing.T) {
	good := &fakeRetriever{kind: "good", hits: []Hit{{ID: "1", Kind: "good"}}}
	bad := &fakeRetriever{kind: "bad", err: context.Canceled}
	m := NewMultiRetriever(good, bad)
	hits, err := m.Search(context.Background(), "q", 10)
	if err != nil {
		t.Fatalf("expected nil err when some hits returned, got %v", err)
	}
	if len(hits) != 1 {
		t.Fatalf("hits = %d, want 1 (failed backend skipped)", len(hits))
	}
}

type fakeRetriever struct {
	kind string
	hits []Hit
	err  error
}

func (f *fakeRetriever) Kind() string { return f.kind }
func (f *fakeRetriever) Index(_ context.Context, _ Corpus) error {
	return f.err
}
func (f *fakeRetriever) Search(_ context.Context, _ string, _ int) ([]Hit, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.hits, nil
}
