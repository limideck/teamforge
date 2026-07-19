// Package symbol extracts a lightweight symbol graph from source files using
// the Go AST. It powers impact analysis: given a file or symbol an agent is
// about to change, TeamForge can report which upstream callers (and downstream
// callees) would be affected.
//
// The extractor deliberately stays dependency-free (only go/ast + go/parser)
// so it can run on any indexed repository without an external language server.
package symbol

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strings"
)

// Kind classifies a declaration.
type Kind string

const (
	KindFunc   Kind = "func"
	KindMethod Kind = "method"
	KindType   Kind = "type"
	KindVar    Kind = "var"
	KindConst  Kind = "const"
)

// Symbol is one declaration in a file.
type Symbol struct {
	// ID is a stable, repo-unique key: "path:name" for package-level funcs and
	// types, or "path:Receiver.name" for methods. It is the join key for edges.
	ID string
	// Name is the unqualified declaration name (e.g. "ParseFile").
	Name string
	// Kind is func/method/type/var/const.
	Kind Kind
	// Receiver is the method receiver type name, empty for non-methods.
	Receiver string
	// Signature is the (possibly truncated) declaration signature for display.
	Signature string
	// Path is the source file path.
	Path string
	// DefLine / EndLine are 1-based source line numbers.
	DefLine int
	EndLine int
}

// Edge is a call/reference relationship between two symbols. Caller and Callee
// are Symbol.ID values; Callee may be unresolved (no matching in-file symbol)
// in which case it carries only a name in CalleeName.
type Edge struct {
	Caller     string
	Callee     string
	CalleeName string
	// Line is where the call site occurs (1-based), for display.
	Line int
}

// FileGraph is the extraction result for one file.
type FileGraph struct {
	Path  string
	Hash  string
	Signs []Symbol
	Edges []Edge
}

// ExtractFile parses content as a Go source file and returns its symbols and
// the call edges between them. Non-Go files return an empty graph (the caller
// may skip them). Parse errors return an empty graph and the error so indexing
// stays best-effort.
func ExtractFile(path, hash string, content []byte) (FileGraph, error) {
	g := FileGraph{Path: path, Hash: hash}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, path, content, parser.ParseComments)
	if err != nil {
		return g, err
	}

	// Pass 1: collect declared symbols and their qualified IDs.
	symbols := map[string]Symbol{}
	for _, decl := range f.Decls {
		sym := declSymbol(fset, path, decl)
		if sym == nil {
			continue
		}
		symbols[sym.ID] = *sym
		g.Signs = append(g.Signs, *sym)
	}

	// Pass 2: walk every function body for call expressions, resolving callees
	// to in-file symbol IDs when possible.
	for _, decl := range f.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Body == nil {
			continue
		}
		callerID := symbolID(path, fn)
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			pos := fset.Position(call.Pos())
			name, recv := callName(call.Fun)
			if name == "" {
				return true
			}
			calleeID := ""
			if recv != "" {
				calleeID = path + ":" + recv + "." + name
			} else {
				calleeID = path + ":" + name
			}
			if _, found := symbols[calleeID]; !found {
				calleeID = "" // unresolved (external/builtin/closure)
			}
			g.Edges = append(g.Edges, Edge{
				Caller:     callerID,
				Callee:     calleeID,
				CalleeName: qualifiedName(recv, name),
				Line:       pos.Line,
			})
			return true
		})
	}

	return g, nil
}

// declSymbol builds a Symbol from a top-level declaration.
func declSymbol(fset *token.FileSet, path string, decl ast.Decl) *Symbol {
	switch d := decl.(type) {
	case *ast.FuncDecl:
		recv := ""
		if d.Recv != nil && len(d.Recv.List) > 0 {
			recv = recvTypeName(d.Recv.List[0].Type)
		}
		id := symbolID(path, d)
		return &Symbol{
			ID:        id,
			Name:      d.Name.Name,
			Kind:      kindForDecl(d),
			Receiver:  recv,
			Signature: signatureOf(d),
			Path:      path,
			DefLine:   fset.Position(d.Pos()).Line,
			EndLine:   fset.Position(d.End()).Line,
		}
	case *ast.GenDecl:
		if d.Tok == token.TYPE {
			if len(d.Specs) == 1 {
				if ts, ok := d.Specs[0].(*ast.TypeSpec); ok {
					return &Symbol{
						ID:      path + ":" + ts.Name.Name,
						Name:    ts.Name.Name,
						Kind:    KindType,
						Path:    path,
						DefLine: fset.Position(d.Pos()).Line,
						EndLine: fset.Position(d.End()).Line,
					}
				}
			}
		}
	}
	return nil
}

func kindForDecl(fn *ast.FuncDecl) Kind {
	if fn.Recv != nil && len(fn.Recv.List) > 0 {
		return KindMethod
	}
	return KindFunc
}

func symbolID(path string, fn *ast.FuncDecl) string {
	if fn.Recv != nil && len(fn.Recv.List) > 0 {
		return path + ":" + recvTypeName(fn.Recv.List[0].Type) + "." + fn.Name.Name
	}
	return path + ":" + fn.Name.Name
}

func recvTypeName(t ast.Expr) string {
	switch e := t.(type) {
	case *ast.Ident:
		return e.Name
	case *ast.StarExpr:
		return recvTypeName(e.X)
	case *ast.IndexExpr:
		return recvTypeName(e.X)
	case *ast.IndexListExpr:
		return recvTypeName(e.X)
	case *ast.SelectorExpr:
		return recvTypeName(e.X)
	}
	return ""
}

func signatureOf(fn *ast.FuncDecl) string {
	var b strings.Builder
	b.WriteString("func ")
	if fn.Recv != nil && len(fn.Recv.List) > 0 {
		b.WriteString("(")
		b.WriteString(recvTypeName(fn.Recv.List[0].Type))
		b.WriteString(") ")
	}
	b.WriteString(fn.Name.Name)
	b.WriteString(paramsString(fn.Type.Params))
	if fn.Type.Results != nil && len(fn.Type.Results.List) > 0 {
		b.WriteString(" ")
		b.WriteString(paramsString(fn.Type.Results))
	}
	return b.String()
}

func paramsString(fl *ast.FieldList) string {
	if fl == nil {
		return "()"
	}
	var parts []string
	for _, f := range fl.List {
		parts = append(parts, exprString(f.Type))
	}
	if len(parts) == 1 {
		return "(" + parts[0] + ")"
	}
	return "(" + strings.Join(parts, ", ") + ")"
}

func exprString(e ast.Expr) string {
	switch t := e.(type) {
	case *ast.Ident:
		return t.Name
	case *ast.StarExpr:
		return "*" + exprString(t.X)
	case *ast.SelectorExpr:
		return exprString(t.X) + "." + t.Sel.Name
	case *ast.ArrayType:
		return "[]" + exprString(t.Elt)
	case *ast.MapType:
		return "map[" + exprString(t.Key) + "]" + exprString(t.Value)
	case *ast.InterfaceType:
		return "interface{}"
	case *ast.Ellipsis:
		return "..." + exprString(t.Elt)
	case *ast.FuncType:
		return "func" + paramsString(t.Params)
	}
	return "..."
}

// callName returns the called function name and (optional) receiver type from a
// call expression's function sub-expression.
func callName(fun ast.Expr) (name, recv string) {
	switch e := fun.(type) {
	case *ast.Ident:
		return e.Name, ""
	case *ast.SelectorExpr:
		// e.X is the receiver/base; e.Sel is the method/field name.
		if id, ok := e.X.(*ast.Ident); ok {
			return e.Sel.Name, id.Name
		}
		// qualified base (pkg.Var) — treat the base expr as receiver for ID
		// resolution only when it names a type-like local; otherwise it is
		// external and unresolved.
		return e.Sel.Name, exprString(e.X)
	}
	return "", ""
}

func qualifiedName(recv, name string) string {
	if recv != "" {
		return recv + "." + name
	}
	return name
}
