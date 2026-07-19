package codeintel

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"

	"github.com/limideck/teamforge/internal/codeintel/symbol"
	"github.com/limideck/teamforge/pkg/tools"
)

// Tools bundles the code-intelligence tools exposed to agents. They share a
// single in-memory Indexer instance so that an agent can index a repository and
// then search it within the same session.
//
// During the integration phase the index is process-local and mutable via the
// code_index tool. Persistence (pgvector + symbol graph) arrives in the refactor
// phase.
type Tools struct {
	indexer *Indexer
}

// NewTools constructs the code-intel tool set over the given indexer.
func NewTools(indexer *Indexer) *Tools {
	return &Tools{indexer: indexer}
}

// Tools returns the registerable tool set.
func (t *Tools) Tools() []tools.Tool {
	return []tools.Tool{
		&indexTool{indexer: t.indexer},
		&searchTool{indexer: t.indexer},
		&impactTool{indexer: t.indexer},
	}
}

// indexTool indexes a directory (or repository root) for code search.
type indexTool struct {
	indexer *Indexer
}

func (tool *indexTool) Definition() tools.Definition {
	return tools.Definition{
		Name:        "code_index",
		Description: "Index a local directory or repository for semantic code search. Recursively chunks source files (skipping .git/node_modules/vendor) and builds a BM25 + vector hybrid index. Call this before code_search. Re-indexing the same path replaces the prior index.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"path": map[string]any{
					"type":        "string",
					"description": "Absolute path to the directory or repository root to index.",
				},
			},
			"required": []string{"path"},
		},
	}
}

func (tool *indexTool) Execute(ctx context.Context, args map[string]any) (string, error) {
	raw, ok := args["path"].(string)
	if !ok || raw == "" {
		return "", fmt.Errorf("code_index: path is required")
	}
	path, err := filepath.Abs(raw)
	if err != nil {
		return "", fmt.Errorf("code_index: invalid path: %w", err)
	}
	if err := tool.indexer.IndexDir(ctx, path); err != nil {
		return "", fmt.Errorf("code_index: %w", err)
	}
	h := tool.indexer.Health()
	out := map[string]any{
		"indexed_path":       path,
		"chunks_indexed":     h.LastIndexTotalChunks,
		"semantic_chunks":    h.LastIndexSemanticCount,
		"index_duration_ms":  h.LastIndexDurationMs,
		"semantic_available": h.LastIndexSemanticCount > 0,
	}
	b, _ := json.Marshal(out)
	return string(b), nil
}

// searchTool runs hybrid (BM25 + vector) search over the indexed corpus.
type searchTool struct {
	indexer *Indexer
}

func (tool *searchTool) Definition() tools.Definition {
	return tools.Definition{
		Name:        "code_search",
		Description: "Search the indexed codebase with hybrid retrieval (keyword BM25 fused with vector similarity). Returns the most relevant code chunks with file paths and line numbers. Index the target path first with code_index.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"query": map[string]any{
					"type":        "string",
					"description": "Natural-language or keyword query, e.g. \"function that authenticates a user\" or \"parseConfig\".",
				},
				"limit": map[string]any{
					"type":        "integer",
					"description": "Maximum number of chunks to return (default 5).",
					"default":     5,
				},
			},
			"required": []string{"query"},
		},
	}
}

func (tool *searchTool) Execute(ctx context.Context, args map[string]any) (string, error) {
	query, ok := args["query"].(string)
	if !ok || query == "" {
		return "", fmt.Errorf("code_search: query is required")
	}
	limit := 5
	if l, ok := args["limit"].(float64); ok && l > 0 {
		limit = int(l)
	}

	chunks, err := tool.indexer.Search(ctx, query, limit)
	if err != nil {
		return "", fmt.Errorf("code_search: %w", err)
	}
	if len(chunks) == 0 {
		return "code_search: no results. Index a directory first with code_index.", nil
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
	b, _ := json.Marshal(hits)
	return string(b), nil
}

var (
	_ tools.Tool = (*indexTool)(nil)
	_ tools.Tool = (*searchTool)(nil)
	_ tools.Tool = (*impactTool)(nil)
)

// impactTool reports the blast radius of changing a file or symbol.
type impactTool struct {
	indexer *Indexer
}

func (tool *impactTool) Definition() tools.Definition {
	return tools.Definition{
		Name: "code_impact",
		Description: "Show the impact of changing a file or symbol before editing it. " +
			"Returns the upstream callers (dependents) and downstream callees for the " +
			"target, so an agent can see what might break. Index the target path first " +
			"with code_index. Pass path to analyze a whole file, or symbol " +
			"(\"path:Name\" or \"path:Receiver.Name\") to scope to one declaration.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"path": map[string]any{
					"type":        "string",
					"description": "Absolute path to the file (or directory) to analyze.",
				},
				"symbol": map[string]any{
					"type":        "string",
					"description": "Optional symbol ID to scope the analysis, e.g. \"internal/foo/foo.go:ParseConfig\" or \"internal/foo/foo.go:Service.Run\".",
				},
			},
			"required": []string{"path"},
		},
	}
}

func (tool *impactTool) Execute(ctx context.Context, args map[string]any) (string, error) {
	raw, ok := args["path"].(string)
	if !ok || raw == "" {
		return "", fmt.Errorf("code_impact: path is required")
	}
	path, err := filepath.Abs(raw)
	if err != nil {
		return "", fmt.Errorf("code_impact: invalid path: %w", err)
	}
	var symbolID string
	if s, ok := args["symbol"].(string); ok {
		symbolID = s
	}

	impacts, err := tool.indexer.ImpactPath(symbolID, path)
	if err != nil {
		return "", fmt.Errorf("code_impact: %w", err)
	}
	if len(impacts) == 0 {
		return "code_impact: no symbols found. Index the path first with code_index.", nil
	}

	type impactOut struct {
		Symbol     symRef   `json:"symbol"`
		Upstream   []symRef `json:"upstream"`
		Downstream []symRef `json:"downstream"`
	}
	out := make([]impactOut, 0, len(impacts))
	for _, imp := range impacts {
		out = append(out, impactOut{
			Symbol:     toSymRef(imp.Changed),
			Upstream:   toSymRefs(imp.Upstream),
			Downstream: toSymRefs(imp.Downstream),
		})
	}
	b, _ := json.Marshal(out)
	return string(b), nil
}

// symRef is the JSON shape returned by the code_impact tool.
type symRef struct {
	Path      string `json:"path"`
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	Signature string `json:"signature,omitempty"`
}

func toSymRef(s symbol.Symbol) symRef {
	return symRef{Path: s.Path, Name: s.Name, Kind: string(s.Kind), Signature: s.Signature}
}

func toSymRefs(ss []symbol.Symbol) []symRef {
	refs := make([]symRef, 0, len(ss))
	for _, s := range ss {
		refs = append(refs, toSymRef(s))
	}
	return refs
}
