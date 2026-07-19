package codeintel_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/limideck/teamforge/internal/codeintel"
	"github.com/limideck/teamforge/pkg/tools"
)

func writeFile(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestCodeTools_IndexThenSearch(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "auth.go", "package demo\n\nfunc Authenticate(user string) bool { return user != \"\" }")
	writeFile(t, dir, "ui.go", "package demo\n\nfunc Render(items []string) string { return \"\" }")

	idx := codeintel.NewIndexer(dirMockEmbedder{})
	ts := codeintel.NewTools(idx)

	var indexT, searchT tools.Tool
	for _, tool := range ts.Tools() {
		switch tool.Definition().Name {
		case "code_index":
			indexT = tool
		case "code_search":
			searchT = tool
		}
	}
	if indexT == nil || searchT == nil {
		t.Fatal("expected code_index and code_search tools")
	}

	// Index.
	if _, err := indexT.Execute(context.Background(), map[string]any{"path": dir}); err != nil {
		t.Fatalf("code_index: %v", err)
	}

	// Search.
	out, err := searchT.Execute(context.Background(), map[string]any{"query": "Authenticate", "limit": 3})
	if err != nil {
		t.Fatalf("code_search: %v", err)
	}

	var hits []struct {
		Path string `json:"path"`
	}
	if err := json.Unmarshal([]byte(out), &hits); err != nil {
		t.Fatalf("unmarshal hits: %v (raw: %s)", err, out)
	}
	if len(hits) == 0 {
		t.Fatal("expected at least one hit")
	}
	found := false
	for _, h := range hits {
		if filepath.Base(h.Path) == "auth.go" {
			found = true
		}
	}
	if !found {
		t.Errorf("expected auth.go in hits, got %s", out)
	}
}

func TestCodeTools_SearchBeforeIndex(t *testing.T) {
	idx := codeintel.NewIndexer(nil)
	ts := codeintel.NewTools(idx)
	var searchT tools.Tool
	for _, tool := range ts.Tools() {
		if tool.Definition().Name == "code_search" {
			searchT = tool
		}
	}
	out, err := searchT.Execute(context.Background(), map[string]any{"query": "anything"})
	if err != nil {
		t.Fatalf("code_search should not error pre-index: %v", err)
	}
	if out == "" {
		t.Fatal("expected a graceful no-results message")
	}
}
