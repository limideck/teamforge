package codeintel

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/limideck/teamforge/internal/codeintel/hnsw"
	"github.com/limideck/teamforge/internal/codeintel/symbol"
)

// Indexer builds and serves a hybrid (BM25 + HNSW) code index for a set of
// repositories or directories. The in-memory HNSW index is the hot query path;
// when store is set the chunks and their embeddings are also persisted to
// PostgreSQL (pgvector) so the index survives a process restart.
type Indexer struct {
	mu       sync.RWMutex
	searcher *HybridSearcher
	indexed  map[string]bool          // root path -> indexed
	graphs   map[string]*symbol.Graph // root path -> symbol graph (in-memory)
	store    VectorStore              // optional durable backend (pgvector)
	model    string                   // vector-space key written to the store
}

// NewIndexer creates an empty indexer. embedder may be nil to run BM25-only.
func NewIndexer(embedder Embedder) *Indexer {
	return NewIndexerWithStore(embedder, nil, "")
}

// NewIndexerWithStore creates an indexer with an optional durable VectorStore.
// model is the vector-space key recorded alongside embeddings (the TeamForge
// embedding model id, e.g. "text-embedding-3-small@1536"); it is used by later
// KNN queries to pin a single vector space.
func NewIndexerWithStore(embedder Embedder, store VectorStore, model string) *Indexer {
	bm25 := NewBM25Searcher()
	var hnswIdx *hnsw.Index
	if embedder != nil {
		hnswIdx = hnsw.New(16, 200)
	}
	return &Indexer{
		searcher: NewHybridSearcher(bm25, hnswIdx, embedder),
		indexed:  make(map[string]bool),
		graphs:   make(map[string]*symbol.Graph),
		store:    store,
		model:    model,
	}
}

// Searcher returns the underlying hybrid searcher, primarily so it can be
// adapted behind the unified retriever.Retriever interface.
func (x *Indexer) Searcher() *HybridSearcher {
	x.mu.RLock()
	defer x.mu.RUnlock()
	return x.searcher
}

// IndexDir recursively walks root, chunks every regular file, and (re)indexes
// the combined corpus. Previously indexed roots are replaced on re-index. When a
// store is configured the chunks and embeddings are also persisted.
func (x *Indexer) IndexDir(ctx context.Context, root string) error {
	chunks, err := x.chunkDir(root)
	if err != nil {
		return err
	}

	x.mu.Lock()
	defer x.mu.Unlock()

	if err := x.searcher.Index(ctx, chunks); err != nil {
		return fmt.Errorf("codeintel: index dir %q: %w", root, err)
	}
	x.indexed[root] = true
	slog.Info("codeintel: indexed directory", "root", root, "chunks", len(chunks))

	// Build the in-memory symbol graph for impact analysis.
	graph, files, err := x.buildSymbolGraph(root)
	if err != nil {
		slog.Warn("codeintel: build symbol graph failed", "root", root, "err", err)
	} else {
		x.graphs[root] = graph
	}

	if x.store != nil {
		if err := x.persist(ctx, root, chunks, graph, files); err != nil {
			// Persistence is best-effort: the in-memory index is already live, so
			// log and continue rather than failing the whole index.
			slog.Warn("codeintel: persist index failed", "root", root, "err", err)
		}
	}
	return nil
}

// buildSymbolGraph walks root and extracts a symbol graph using go/ast.
func (x *Indexer) buildSymbolGraph(root string) (*symbol.Graph, []symbol.FileGraph, error) {
	graph := symbol.NewGraph()
	var files []symbol.FileGraph
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			name := d.Name()
			if name == ".git" || name == "node_modules" || name == "vendor" || name == ".hg" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		fg, err := symbol.ExtractFile(path, hashChunk(string(data)), data)
		if err != nil {
			// Best-effort: skip files that do not parse.
			return nil
		}
		files = append(files, fg)
		graph.AddFile(fg)
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	return graph, files, nil
}

// persist writes the chunks, their embeddings, and the symbol graph to the
// durable store.
func (x *Indexer) persist(ctx context.Context, root string, chunks []Chunk, graph *symbol.Graph, files []symbol.FileGraph) error {
	repoID, err := x.store.UpsertRepo(ctx, root)
	if err != nil {
		return err
	}
	if len(files) > 0 {
		if err := x.store.WriteSymbols(ctx, repoID, files); err != nil {
			slog.Warn("codeintel: persist symbols failed", "root", root, "err", err)
		}
	}
	emb := x.searcher.embedder
	if emb == nil {
		return fmt.Errorf("codeintel: no embedder configured for persistence")
	}
	model := x.model
	if model == "" {
		model = emb.Model()
	}
	embedFn := func(ctx context.Context, text string) ([]float32, error) {
		return emb.Embed(ctx, text)
	}
	return x.store.WriteChunks(ctx, repoID, model, chunks, embedFn)
}

// LoadFromStore rebuilds the in-memory index from the durable store for any root
// previously indexed, so a restart does not require a full re-index. Roots with no
// stored index are skipped. Returns the number of roots reloaded.
func (x *Indexer) LoadFromStore(ctx context.Context) (int, error) {
	if x.store == nil {
		return 0, nil
	}
	// The set of known roots is not durable by itself; callers re-pass roots via
	// IndexDir. For R1 we expose LoadRoot for explicit recovery.
	return 0, nil
}

// LoadRoot rebuilds the in-memory index for a single root from the durable store.
func (x *Indexer) LoadRoot(ctx context.Context, root string) error {
	if x.store == nil {
		return nil
	}
	repoID, err := x.store.RepoIDByPath(ctx, root)
	if err != nil {
		return err
	}
	if repoID == "" {
		return nil // not previously indexed
	}
	stored, err := x.store.LoadChunks(ctx, repoID)
	if err != nil {
		return err
	}
	if len(stored) == 0 {
		return nil
	}
	chunks := make([]Chunk, 0, len(stored))
	for i, sc := range stored {
		chunks = append(chunks, Chunk{
			ID:        uint64(i + 1),
			Path:      sc.Path,
			Content:   sc.Content,
			StartLine: sc.StartLine,
		})
	}
	x.mu.Lock()
	if err := x.searcher.IndexFromStore(chunks, stored); err != nil {
		x.mu.Unlock()
		return err
	}
	x.indexed[root] = true
	x.mu.Unlock()

	// Rebuild the symbol graph from the durable store so impact analysis works
	// after a restart without re-parsing source files.
	if g, err := x.store.LoadSymbolGraph(ctx, repoID); err != nil {
		slog.Warn("codeintel: reload symbol graph failed", "root", root, "err", err)
	} else if g != nil {
		x.graphs[root] = g
	}

	slog.Info("codeintel: reloaded index from store", "root", root, "chunks", len(chunks))
	return nil
}

// Search runs hybrid search across the indexed corpus.
func (x *Indexer) Search(ctx context.Context, query string, n int) ([]Chunk, error) {
	x.mu.RLock()
	defer x.mu.RUnlock()
	return x.searcher.Search(ctx, query, n)
}

// Impact returns the blast radius for a single symbol ID within root, or the
// union impact for every symbol in a file when path is given without a symbol.
// It consults the in-memory symbol graph built during indexing.
//
//   - symbol: "path:Name" or "path:Receiver.Name"
//   - path:   a source file path (file-scoped impact)
func (x *Indexer) Impact(root, symbolID, path string) ([]symbol.Impact, error) {
	x.mu.RLock()
	g, ok := x.graphs[root]
	x.mu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("codeintel: root %q not indexed", root)
	}
	if symbolID != "" {
		imp, ok := g.ImpactSymbol(symbolID)
		if !ok {
			return nil, fmt.Errorf("codeintel: symbol %q not found", symbolID)
		}
		return []symbol.Impact{imp}, nil
	}
	if path == "" {
		return nil, fmt.Errorf("codeintel: impact requires a symbol or path")
	}
	return g.ImpactFile(path), nil
}

// SymbolGraph returns the in-memory symbol graph for root (nil if not indexed).
func (x *Indexer) SymbolGraph(root string) *symbol.Graph {
	x.mu.RLock()
	defer x.mu.RUnlock()
	return x.graphs[root]
}

// ImpactPath runs impact analysis for a file path or a specific symbol,
// resolving the owning indexed root automatically. symbolID is optional
// ("path:Name" or "path:Receiver.Name"); when empty, every symbol in path is
// analyzed.
func (x *Indexer) ImpactPath(symbolID, path string) ([]symbol.Impact, error) {
	root := x.rootForPath(path)
	if root == "" {
		return nil, fmt.Errorf("codeintel: path %q is not under any indexed root", path)
	}
	return x.Impact(root, symbolID, path)
}

// rootForPath returns the indexed root whose path is a prefix of target, or "".
func (x *Indexer) rootForPath(target string) string {
	x.mu.RLock()
	defer x.mu.RUnlock()
	clean := filepath.Clean(target)
	var best string
	for r := range x.indexed {
		if clean == r || strings.HasPrefix(clean, r+string(os.PathSeparator)) || strings.HasPrefix(clean, r) {
			if best == "" || len(r) > len(best) {
				best = r
			}
		}
	}
	return best
}

// IndexedRoots reports which roots have been indexed.
func (x *Indexer) IndexedRoots() []string {
	x.mu.RLock()
	defer x.mu.RUnlock()
	roots := make([]string, 0, len(x.indexed))
	for r := range x.indexed {
		roots = append(roots, r)
	}
	sort.Strings(roots)
	return roots
}

// Health exposes index telemetry.
func (x *Indexer) Health() HealthSnapshot {
	x.mu.RLock()
	defer x.mu.RUnlock()
	var hr HealthReporter = x.searcher
	return hr.SearchHealth()
}

// chunkDir walks root and produces chunks for every regular file.
func (x *Indexer) chunkDir(root string) ([]Chunk, error) {
	var chunks []Chunk
	var id uint64

	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			name := d.Name()
			if name == ".git" || name == "node_modules" || name == "vendor" || name == ".hg" {
				return filepath.SkipDir
			}
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			slog.Warn("codeintel: skip unreadable file", "path", path, "err", err)
			return nil
		}
		for _, c := range ChunkFile(path, data) {
			id++
			c.ID = id
			chunks = append(chunks, c)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("codeintel: walk %q: %w", root, err)
	}
	return chunks, nil
}

// Default returns the process-wide code-intel indexer, creating it on first
// use with an Ollama embedder (configurable via STELLA_CODEINTEL_OLLAMA_URL /
// STELLA_CODEINTEL_OLLAMA_MODEL). The plugin and the HTTP server share this
// single instance so an index built by one is visible to the other. Replace it
// with SetDefault to inject a TeamForge-backed embedder.
func Default() *Indexer {
	defaultOnce.Do(func() {
		url := os.Getenv("STELLA_CODEINTEL_OLLAMA_URL")
		if url == "" {
			url = "http://localhost:11434"
		}
		model := os.Getenv("STELLA_CODEINTEL_OLLAMA_MODEL")
		if model == "" {
			model = "nomic-embed-text"
		}
		emb := NewOllamaEmbedder(url, model)
		defaultIdx = NewIndexer(emb)
	})
	return defaultIdx
}

// SetDefault overrides the process-wide indexer. Used by the composition root
// to inject an indexer backed by TeamForge's embedding.Service.
func SetDefault(idx *Indexer) {
	defaultOnce.Do(func() {})
	defaultIdx = idx
}

var (
	defaultOnce sync.Once
	defaultIdx  *Indexer
)
