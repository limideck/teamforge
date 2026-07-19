package symbol

import (
	"sort"
)

// Graph is an in-memory symbol graph accumulated across files. It supports
// impact analysis: given a changed symbol or file, report the upstream callers
// (who depends on it) and downstream callees (what it depends on).
type Graph struct {
	symbols map[string]Symbol
	// out[caller] -> set of callee IDs (forward edges)
	out map[string]map[string]bool
	// in[callee] -> set of caller IDs (reverse edges)
	in map[string]map[string]bool
}

// NewGraph returns an empty graph.
func NewGraph() *Graph {
	return &Graph{
		symbols: map[string]Symbol{},
		out:     map[string]map[string]bool{},
		in:      map[string]map[string]bool{},
	}
}

// AddFile merges one file's extraction result into the graph.
func (g *Graph) AddFile(fg FileGraph) {
	for _, s := range fg.Signs {
		g.symbols[s.ID] = s
	}
	for _, e := range fg.Edges {
		if e.Caller == "" || e.Callee == "" {
			continue
		}
		if g.out[e.Caller] == nil {
			g.out[e.Caller] = map[string]bool{}
		}
		g.out[e.Caller][e.Callee] = true
		if g.in[e.Callee] == nil {
			g.in[e.Callee] = map[string]bool{}
		}
		g.in[e.Callee][e.Caller] = true
	}
}

// Symbol returns a symbol by ID, if known.
func (g *Graph) Symbol(id string) (Symbol, bool) {
	s, ok := g.symbols[id]
	return s, ok
}

// AddSymbol inserts a single symbol into the graph (used when rebuilding from
// the durable store).
func (g *Graph) AddSymbol(s Symbol) {
	g.symbols[s.ID] = s
}

// AddEdge inserts a single edge into the graph (used when rebuilding from the
// durable store). Unresolved callees (empty Callee) are skipped.
func (g *Graph) AddEdge(e Edge) {
	if e.Caller == "" || e.Callee == "" {
		return
	}
	if g.out[e.Caller] == nil {
		g.out[e.Caller] = map[string]bool{}
	}
	g.out[e.Caller][e.Callee] = true
	if g.in[e.Callee] == nil {
		g.in[e.Callee] = map[string]bool{}
	}
	g.in[e.Callee][e.Caller] = true
}

// Impact describes the blast radius of a change.
type Impact struct {
	// Changed is the symbol (or representative symbol) that was the query target.
	Changed Symbol
	// Upstream are symbols that call Changed (directly or transitively).
	Upstream []Symbol
	// Downstream are symbols Changed calls (directly or transitively).
	Downstream []Symbol
}

// ImpactSymbol returns the blast radius for a single symbol ID.
func (g *Graph) ImpactSymbol(id string) (Impact, bool) {
	sym, ok := g.symbols[id]
	if !ok {
		return Impact{}, false
	}
	return Impact{
		Changed:    sym,
		Upstream:   g.reachable(id, g.in),
		Downstream: g.reachable(id, g.out),
	}, true
}

// ImpactFile returns the union blast radius for every symbol declared in path.
// It is the right primitive for "I am about to edit this file".
func (g *Graph) ImpactFile(path string) []Impact {
	var impacts []Impact
	seen := map[string]bool{}
	for id, s := range g.symbols {
		if s.Path != path || seen[id] {
			continue
		}
		seen[id] = true
		impacts = append(impacts, Impact{
			Changed:    s,
			Upstream:   g.reachable(id, g.in),
			Downstream: g.reachable(id, g.out),
		})
	}
	sort.Slice(impacts, func(i, j int) bool {
		return impacts[i].Changed.Name < impacts[j].Changed.Name
	})
	return impacts
}

// reachable walks the edge map (forward or reverse) to a fixed depth and
// returns the distinct symbols hit, excluding the start node.
func (g *Graph) reachable(start string, edges map[string]map[string]bool) []Symbol {
	var (
		result   []Symbol
		visited  = map[string]bool{start: true}
		frontier = []string{start}
	)
	// Bound the traversal to avoid pathological blow-ups on huge cyclic graphs.
	const maxDepth = 12
	for depth := 0; depth < maxDepth && len(frontier) > 0; depth++ {
		var next []string
		for _, node := range frontier {
			for nb := range edges[node] {
				if visited[nb] {
					continue
				}
				visited[nb] = true
				if s, ok := g.symbols[nb]; ok {
					result = append(result, s)
				}
				next = append(next, nb)
			}
		}
		frontier = next
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].Path != result[j].Path {
			return result[i].Path < result[j].Path
		}
		return result[i].Name < result[j].Name
	})
	return result
}
