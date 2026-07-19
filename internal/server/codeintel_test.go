package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/limideck/teamforge/internal/codeintel"
)

func newCodeIntelServer(t *testing.T) *Server {
	t.Helper()
	t.Setenv("STELLA_CODEINTEL_OLLAMA_URL", "http://127.0.0.1:0")
	return &Server{codeintel: codeintel.Default()}
}

func TestCodeIntelIndexAndSearch(t *testing.T) {
	srv := newCodeIntelServer(t)

	dir := t.TempDir()
	src := "package demo\n\nfunc Authenticate(user string) bool { return user != \"\" }"
	if err := os.WriteFile(filepath.Join(dir, "auth.go"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}

	// Index.
	body, _ := json.Marshal(map[string]any{"path": dir})
	req := httptest.NewRequest(http.MethodPost, "/api/codeintel/index", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	srv.CodeIntelIndex(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("index status = %d, body %s", rec.Code, rec.Body.String())
	}

	// Search.
	req = httptest.NewRequest(http.MethodGet, "/api/codeintel/search?q=Authenticate&limit=1", nil)
	req = req.WithContext(context.Background())
	rec = httptest.NewRecorder()
	srv.CodeIntelSearch(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("search status = %d, body %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Results []struct {
			Path string `json:"path"`
		} `json:"results"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("unmarshal: %v (raw %s)", err, rec.Body.String())
	}
	if len(out.Results) == 0 {
		t.Fatal("expected at least one search result")
	}
	if filepath.Base(out.Results[0].Path) != "auth.go" {
		t.Errorf("expected auth.go, got %s", out.Results[0].Path)
	}
}

func TestCodeIntelSearchMissingQuery(t *testing.T) {
	srv := newCodeIntelServer(t)
	req := httptest.NewRequest(http.MethodGet, "/api/codeintel/search", nil)
	rec := httptest.NewRecorder()
	srv.CodeIntelSearch(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", rec.Code)
	}
}

func TestCodeIntelIndexDisabled(t *testing.T) {
	srv := &Server{} // nil codeintel
	req := httptest.NewRequest(http.MethodPost, "/api/codeintel/index", nil)
	rec := httptest.NewRecorder()
	srv.CodeIntelIndex(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when disabled, got %d", rec.Code)
	}
}

func TestCodeIntelImpact(t *testing.T) {
	srv := newCodeIntelServer(t)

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

	// Index.
	body, _ := json.Marshal(map[string]any{"path": dir})
	req := httptest.NewRequest(http.MethodPost, "/api/codeintel/index", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	srv.CodeIntelIndex(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("index status = %d, body %s", rec.Code, rec.Body.String())
	}

	// Impact on the callee Helper: Caller should appear as an upstream dependent.
	req = httptest.NewRequest(http.MethodGet,
		"/api/codeintel/impact?path="+filepath.Join(dir, "demo.go")+"&symbol="+filepath.Join(dir, "demo.go")+":Helper", nil)
	rec = httptest.NewRecorder()
	srv.CodeIntelImpact(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("impact status = %d, body %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Impacts []struct {
			Symbol     symRef   `json:"symbol"`
			Upstream   []symRef `json:"upstream"`
			Downstream []symRef `json:"downstream"`
		} `json:"impacts"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("unmarshal: %v (raw %s)", err, rec.Body.String())
	}
	if len(out.Impacts) != 1 {
		t.Fatalf("expected 1 impact, got %d", len(out.Impacts))
	}
	if out.Impacts[0].Symbol.Name != "Helper" {
		t.Fatalf("expected impact for Helper, got %s", out.Impacts[0].Symbol.Name)
	}
	foundCaller := false
	for _, u := range out.Impacts[0].Upstream {
		if u.Name == "Caller" {
			foundCaller = true
		}
	}
	if !foundCaller {
		t.Errorf("expected Caller in upstream of Helper, got %+v", out.Impacts[0].Upstream)
	}
}
