package codeintel_test

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/limideck/teamforge/internal/codeintel"
)

// dirMockEmbedder assigns a deterministic 4-dim vector so HNSW has something to
// index without a real embedding backend.
type dirMockEmbedder struct{}

func (dirMockEmbedder) Embed(_ context.Context, text string) ([]float32, error) {
	hash := uint32(5381)
	for _, c := range text {
		hash = ((hash << 5) + hash) + uint32(c)
	}
	vec := make([]float32, 4)
	for i := range vec {
		val := math.Sin(float64(hash>>uint(i)) / 100.0)
		vec[i] = float32(val)
	}
	var norm float32
	for _, v := range vec {
		norm += v * v
	}
	norm = float32(math.Sqrt(float64(norm)))
	for i := range vec {
		vec[i] /= norm
	}
	return vec, nil
}

func (dirMockEmbedder) Dimensions() int { return 4 }
func (dirMockEmbedder) Model() string   { return "mock@4" }

func TestIndexer_IndexDirAndSearch(t *testing.T) {
	dir := t.TempDir()
	// Write two Go files with distinct content.
	srcA := "package demo\n\nfunc Authenticate(user string) bool { return user != \"\" }"
	srcB := "package demo\n\nfunc RenderDashboard(items []string) string { return \"\" }"
	if err := os.WriteFile(filepath.Join(dir, "auth.go"), []byte(srcA), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ui.go"), []byte(srcB), 0o644); err != nil {
		t.Fatal(err)
	}

	idx := codeintel.NewIndexer(dirMockEmbedder{})
	if err := idx.IndexDir(context.Background(), dir); err != nil {
		t.Fatalf("IndexDir: %v", err)
	}

	roots := idx.IndexedRoots()
	if len(roots) != 1 || roots[0] != dir {
		t.Fatalf("expected indexed root %q, got %v", dir, roots)
	}

	results, err := idx.Search(context.Background(), "Authenticate", 5)
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(results) == 0 {
		t.Fatal("expected non-empty search results")
	}
	foundAuth := false
	for _, r := range results {
		if filepath.Base(r.Path) == "auth.go" {
			foundAuth = true
		}
	}
	if !foundAuth {
		t.Errorf("expected auth.go among results, got %v", results)
	}
}

func TestIndexer_BM25Only(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "main.go"),
		[]byte("package main\n\nfunc main() { println(\"launch\") }"), 0o644); err != nil {
		t.Fatal(err)
	}

	// nil embedder => BM25 only, must still index and search.
	idx := codeintel.NewIndexer(nil)
	if err := idx.IndexDir(context.Background(), dir); err != nil {
		t.Fatalf("IndexDir (bm25-only): %v", err)
	}
	results, err := idx.Search(context.Background(), "launch", 5)
	if err != nil {
		t.Fatalf("Search (bm25-only): %v", err)
	}
	if len(results) == 0 {
		t.Fatal("expected bm25-only results")
	}
}

func TestIndexer_SkipsVCSDirs(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "keep.go"),
		[]byte("package x\n\nfunc Keep() {}"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitDir := filepath.Join(dir, ".git")
	if err := os.MkdirAll(gitDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(gitDir, "ignore.go"),
		[]byte("package y\n\nfunc Ignore() {}"), 0o644); err != nil {
		t.Fatal(err)
	}

	idx := codeintel.NewIndexer(dirMockEmbedder{})
	if err := idx.IndexDir(context.Background(), dir); err != nil {
		t.Fatalf("IndexDir: %v", err)
	}
	results, err := idx.Search(context.Background(), "Ignore", 5)
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	for _, r := range results {
		if filepath.Base(r.Path) == "ignore.go" {
			t.Errorf("indexer should have skipped .git, but found %s", r.Path)
		}
	}
}
