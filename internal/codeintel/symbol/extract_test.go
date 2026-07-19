package symbol

import (
	"testing"
)

const fixture = `package fixture

type Service struct {
	name string
}

func (s *Service) Name() string {
	return s.name
}

func NewService(name string) *Service {
	return &Service{name: name}
}

func Handle() {
	svc := NewService("x")
	svc.Name()
	helper()
}

func helper() {
	NewService("y")
}
`

func extractFixture(t *testing.T) *Graph {
	t.Helper()
	g, err := ExtractFile("svc.go", "h1", []byte(fixture))
	if err != nil {
		t.Fatalf("extract: %v", err)
	}
	graph := NewGraph()
	graph.AddFile(g)
	return graph
}

func TestExtractSymbols(t *testing.T) {
	graph := extractFixture(t)
	want := map[string]Kind{
		"svc.go:Service":      KindType,
		"svc.go:Service.Name": KindMethod,
		"svc.go:NewService":   KindFunc,
		"svc.go:Handle":       KindFunc,
		"svc.go:helper":       KindFunc,
	}
	if len(graph.symbols) != len(want) {
		t.Fatalf("symbol count = %d, want %d (%+v)", len(graph.symbols), len(want), graph.symbols)
	}
	for id, k := range want {
		s, ok := graph.symbols[id]
		if !ok {
			t.Errorf("missing symbol %q", id)
			continue
		}
		if s.Kind != k {
			t.Errorf("symbol %q kind = %q, want %q", id, s.Kind, k)
		}
	}
}

func TestImpactSymbol(t *testing.T) {
	graph := extractFixture(t)

	// helper() is called by Handle(); changing helper should surface Handle as
	// an upstream caller.
	imp, ok := graph.ImpactSymbol("svc.go:helper")
	if !ok {
		t.Fatal("helper impact not found")
	}
	if !containsSymbol(imp.Upstream, "svc.go:Handle") {
		t.Errorf("expected Handle as upstream of helper, got %+v", imp.Upstream)
	}

	// Handle() calls NewService and helper; changing Handle should surface them
	// as downstream callees.
	imp2, ok := graph.ImpactSymbol("svc.go:Handle")
	if !ok {
		t.Fatal("Handle impact not found")
	}
	if !containsSymbol(imp2.Downstream, "svc.go:NewService") {
		t.Errorf("expected NewService as downstream of Handle, got %+v", imp2.Downstream)
	}
	if !containsSymbol(imp2.Downstream, "svc.go:helper") {
		t.Errorf("expected helper as downstream of Handle, got %+v", imp2.Downstream)
	}
}

func TestImpactFile(t *testing.T) {
	graph := extractFixture(t)
	impacts := graph.ImpactFile("svc.go")
	if len(impacts) != 5 {
		t.Fatalf("file impact symbols = %d, want 5", len(impacts))
	}
	// Handle has the largest blast radius.
	var handle *Impact
	for i := range impacts {
		if impacts[i].Changed.Name == "Handle" {
			handle = &impacts[i]
		}
	}
	if handle == nil {
		t.Fatal("Handle not in file impacts")
	}
	if len(handle.Downstream) < 2 {
		t.Errorf("Handle downstream = %d, want >= 2", len(handle.Downstream))
	}
}

func containsSymbol(ss []Symbol, id string) bool {
	for _, s := range ss {
		if s.ID == id {
			return true
		}
	}
	return false
}
