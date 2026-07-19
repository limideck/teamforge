package codeintel_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/limideck/teamforge/internal/codeintel"
	"github.com/limideck/teamforge/internal/codeintel/symbol"
	"github.com/limideck/teamforge/internal/db/dbtest"
)

// fakeEmbedder returns a fixed-width deterministic vector so the test needs no
// real embedding provider.
type fakeEmbedder struct{ dim int }

func (e *fakeEmbedder) Embed(_ context.Context, text string) ([]float32, error) {
	v := make([]float32, e.dim)
	for i := range text {
		v[i%e.dim] += float32(text[i])
	}
	return v, nil
}
func (e *fakeEmbedder) Dimensions() int { return e.dim }
func (e *fakeEmbedder) Model() string   { return "fake@1536" }

func TestPGStorePersistAndReload(t *testing.T) {
	db := dbtest.New(t)
	ctx := context.Background()

	store := codeintel.NewPGStore(db)
	idx := codeintel.NewIndexerWithStore(&fakeEmbedder{dim: 1536}, store, "fake@1536")

	dir := t.TempDir()
	files := map[string]string{
		"auth.go": "package demo\n\nfunc Authenticate(user string) bool { return user != \"\" }",
		"main.go": "package main\n\nfunc main() { Authenticate(\"root\") }",
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	if err := idx.IndexDir(ctx, dir); err != nil {
		t.Fatalf("index: %v", err)
	}

	// The store should now hold both chunks with embeddings.
	repoID, err := store.RepoIDByPath(ctx, dir)
	if err != nil || repoID == "" {
		t.Fatalf("repo not persisted: id=%q err=%v", repoID, err)
	}
	stored, err := store.LoadChunks(ctx, repoID)
	if err != nil {
		t.Fatalf("load chunks: %v", err)
	}
	if len(stored) != 2 {
		t.Fatalf("expected 2 stored chunks, got %d", len(stored))
	}
	for _, sc := range stored {
		if len(sc.Embedding) != 1536 {
			t.Fatalf("expected 1536-d embedding, got %d", len(sc.Embedding))
		}
	}

	// Simulate a restart: a brand-new indexer with the same store reloads the
	// in-memory index from PostgreSQL without re-embedding.
	idx2 := codeintel.NewIndexerWithStore(&fakeEmbedder{dim: 1536}, store, "fake@1536")
	if err := idx2.LoadRoot(ctx, dir); err != nil {
		t.Fatalf("load root: %v", err)
	}
	hits, err := idx2.Search(ctx, "Authenticate", 5)
	if err != nil {
		t.Fatalf("search after reload: %v", err)
	}
	if len(hits) == 0 {
		t.Fatal("expected search hits after reload from store")
	}
	if hits[0].Path == "" {
		t.Fatal("reloaded chunk missing path")
	}
}

func TestPGStoreSymbolGraphPersistAndReload(t *testing.T) {
	db := dbtest.New(t)
	ctx := context.Background()

	store := codeintel.NewPGStore(db)
	idx := codeintel.NewIndexerWithStore(&fakeEmbedder{dim: 1536}, store, "fake@1536")

	dir := t.TempDir()
	src := `package demo

func Caller() {
	Helper()
}

func Helper() {
}
`
	if err := os.WriteFile(filepath.Join(dir, "demo.go"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := idx.IndexDir(ctx, dir); err != nil {
		t.Fatalf("index: %v", err)
	}

	repoID, err := store.RepoIDByPath(ctx, dir)
	if err != nil || repoID == "" {
		t.Fatalf("repo not persisted: id=%q err=%v", repoID, err)
	}

	// The symbol graph should be durable and reloadable from PostgreSQL.
	g, err := store.LoadSymbolGraph(ctx, repoID)
	if err != nil {
		t.Fatalf("load symbol graph: %v", err)
	}
	imp, ok := g.ImpactSymbol(filepath.Join(dir, "demo.go") + ":Helper")
	if !ok {
		t.Fatal("Helper symbol not found in reloaded graph")
	}
	if !hasSymbol(imp.Upstream, "Caller") {
		t.Fatalf("expected Caller as upstream of Helper, got %+v", imp.Upstream)
	}

	// A fresh indexer rebuilding from the store should expose impact analysis
	// without re-parsing source.
	idx2 := codeintel.NewIndexerWithStore(&fakeEmbedder{dim: 1536}, store, "fake@1536")
	if err := idx2.LoadRoot(ctx, dir); err != nil {
		t.Fatalf("load root: %v", err)
	}
	impacts, err := idx2.ImpactPath("", filepath.Join(dir, "demo.go"))
	if err != nil {
		t.Fatalf("impact after reload: %v", err)
	}
	found := false
	for _, im := range impacts {
		if im.Changed.Name == "Helper" {
			for _, u := range im.Upstream {
				if u.Name == "Caller" {
					found = true
				}
			}
		}
	}
	if !found {
		t.Fatal("expected Caller->Helper upstream edge after store reload")
	}
}

func hasSymbol(ss []symbol.Symbol, name string) bool {
	for _, s := range ss {
		if s.Name == name {
			return true
		}
	}
	return false
}
