package main

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"regexp"
	"strings"
)

// Go values: what type is the `x` of `x.Name`?
//
// Only the clicked file is parsed. The declarations of x that are in scope at
// the clicked line are collected (parameters, receivers, named results, `var`,
// `:=`, range variables, type-switch bindings) and the type of the innermost
// one is read from what is written: a declared type, a composite literal,
// `&T{}`, `new(T)`, `make(T, ...)`, a type assertion, an index or range over
// one of those. Anything that needs a type checker (`x := f()`) is left
// unknown and the caller falls back to the workspace-wide search.

// typeDepth bounds how far a variable's type is chased through other variables.
const typeDepth = 4

// goLocalDecl is one declaration of a name.
type goLocalDecl struct {
	name     string
	pos      token.Pos
	lo, hi   token.Pos // the scope the name is visible in
	pkgLevel bool      // declared at package level: visible in the whole file
	typ      ast.Expr  // a written type
	init     ast.Expr  // the initialiser the type comes from
	idx, n   int       // position among n names fed by one initialiser
	rng      int       // 1: the key of a range over init, 2: its value
}

// goScope is the declarations found in a parsed file.
type goScope struct {
	fset  *token.FileSet
	file  *ast.File
	decls map[string][]goLocalDecl
	// lineLo and lineHi bound the clicked line; both are token.NoPos when the
	// line is not known.
	lineLo, lineHi token.Pos
}

// scopeNodes are the nodes that open a scope for the names declared inside.
func isScopeNode(n ast.Node) bool {
	switch n.(type) {
	case *ast.BlockStmt, *ast.CaseClause, *ast.CommClause, *ast.IfStmt, *ast.ForStmt,
		*ast.RangeStmt, *ast.SwitchStmt, *ast.TypeSwitchStmt, *ast.FuncDecl, *ast.FuncLit, *ast.File:
		return true
	}
	return false
}

// newGoScope reads the declarations visible around line (1-based, 0 for the
// whole file) of the parsed file.
func newGoScope(fset *token.FileSet, file *ast.File, line int) *goScope {
	sc := &goScope{fset: fset, file: file, decls: map[string][]goLocalDecl{}}
	tf := fset.File(file.Pos())
	if tf != nil && line > 0 && line <= tf.LineCount() {
		sc.lineLo = tf.LineStart(line)
		if line < tf.LineCount() {
			sc.lineHi = tf.LineStart(line+1) - 1
		} else {
			sc.lineHi = token.Pos(tf.Base() + tf.Size())
		}
	}
	for _, d := range file.Decls {
		switch d := d.(type) {
		case *ast.GenDecl:
			sc.collect(d, file)
		case *ast.FuncDecl:
			if sc.lineLo == token.NoPos || d.Pos() <= sc.lineHi && d.End() >= sc.lineLo {
				sc.collect(d, file)
			}
		}
	}
	return sc
}

// collect walks one top-level declaration and records every name it declares.
func (sc *goScope) collect(root ast.Node, file *ast.File) {
	var stack []ast.Node
	enclosing := func() ast.Node {
		for i := len(stack) - 1; i >= 0; i-- {
			if isScopeNode(stack[i]) {
				return stack[i]
			}
		}
		return file
	}
	add := func(id *ast.Ident, scope ast.Node, d goLocalDecl) {
		if id == nil || id.Name == "_" {
			return
		}
		d.name, d.pos, d.lo, d.hi = id.Name, id.Pos(), scope.Pos(), scope.End()
		_, d.pkgLevel = scope.(*ast.File)
		sc.decls[id.Name] = append(sc.decls[id.Name], d)
	}
	fields := func(fl *ast.FieldList, scope ast.Node) {
		if fl == nil {
			return
		}
		for _, f := range fl.List {
			for _, n := range f.Names {
				add(n, scope, goLocalDecl{typ: f.Type})
			}
		}
	}
	// initFor is the initialiser that feeds name i of n.
	initFor := func(rhs []ast.Expr, i, n int) (ast.Expr, int, int) {
		switch {
		case len(rhs) == n:
			return rhs[i], 0, 1
		case len(rhs) == 1:
			return rhs[0], i, n
		}
		return nil, 0, 1
	}
	ast.Inspect(root, func(n ast.Node) bool {
		if n == nil {
			stack = stack[:len(stack)-1]
			return true
		}
		switch n := n.(type) {
		case *ast.FuncDecl:
			fields(n.Recv, n)
			fields(n.Type.Params, n)
			fields(n.Type.Results, n)
		case *ast.FuncLit:
			fields(n.Type.Params, n)
			fields(n.Type.Results, n)
		case *ast.AssignStmt:
			if n.Tok != token.DEFINE {
				break
			}
			if len(n.Rhs) == 1 {
				if ta, ok := n.Rhs[0].(*ast.TypeAssertExpr); ok && ta.Type == nil {
					break // `v := x.(type)`: handled with the switch
				}
			}
			scope := enclosing()
			for i, l := range n.Lhs {
				if id, ok := l.(*ast.Ident); ok {
					init, idx, cnt := initFor(n.Rhs, i, len(n.Lhs))
					add(id, scope, goLocalDecl{init: init, idx: idx, n: cnt})
				}
			}
		case *ast.RangeStmt:
			if n.Tok != token.DEFINE {
				break
			}
			if id, ok := n.Key.(*ast.Ident); ok {
				add(id, n, goLocalDecl{init: n.X, rng: 1})
			}
			if id, ok := n.Value.(*ast.Ident); ok {
				add(id, n, goLocalDecl{init: n.X, rng: 2})
			}
		case *ast.ValueSpec:
			scope := enclosing()
			for i, id := range n.Names {
				d := goLocalDecl{typ: n.Type}
				if n.Type == nil {
					d.init, d.idx, d.n = initFor(n.Values, i, len(n.Names))
				}
				add(id, scope, d)
			}
		case *ast.TypeSwitchStmt:
			as, ok := n.Assign.(*ast.AssignStmt)
			if !ok || len(as.Lhs) != 1 {
				break
			}
			id, ok := as.Lhs[0].(*ast.Ident)
			if !ok {
				break
			}
			for _, c := range n.Body.List {
				cc, ok := c.(*ast.CaseClause)
				if !ok {
					continue
				}
				d := goLocalDecl{}
				if len(cc.List) == 1 {
					d.typ = cc.List[0]
				}
				add(id, cc, d)
			}
		}
		stack = append(stack, n)
		return true
	})
}

// pick returns the declaration of name that is in scope at positions lo..hi:
// the innermost local one, else a package-level one. With no position it
// returns the first declaration it knows. ok is false when name is not
// declared.
func (sc *goScope) pick(name string, lo, hi token.Pos) (goLocalDecl, bool) {
	ds := sc.decls[name]
	var best goLocalDecl
	found, pkgFound := false, false
	for _, d := range ds {
		switch {
		case d.pkgLevel:
			if !found && !pkgFound {
				best, pkgFound = d, true
			}
		case hi == token.NoPos || d.lo <= hi && d.hi >= lo && d.pos <= hi:
			if !found || d.pos > best.pos {
				best, found = d, true
			}
		}
	}
	return best, found || pkgFound
}

// typeOf is the written type of a declaration, or nil when it cannot be read
// from the source.
func (sc *goScope) typeOf(d goLocalDecl, depth int) ast.Expr {
	if d.typ != nil {
		return d.typ
	}
	if d.init == nil || depth > typeDepth {
		return nil
	}
	t := sc.exprType(d.init, depth+1)
	switch {
	case d.rng == 1:
		return keyOf(t)
	case d.rng == 2:
		return elemOf(t)
	case d.n > 1: // `v, ok := x.(T)` / `v, ok := m[k]`
		if d.idx != 0 {
			return nil
		}
		return t
	}
	return t
}

// exprType is the written type of expression e, or nil. For a tuple initialiser
// (`v, ok := x.(T)`) it is the type of the first value.
func (sc *goScope) exprType(e ast.Expr, depth int) ast.Expr {
	if depth > typeDepth+1 {
		return nil
	}
	switch e := e.(type) {
	case *ast.ParenExpr:
		return sc.exprType(e.X, depth)
	case *ast.UnaryExpr:
		if e.Op == token.AND {
			return sc.exprType(e.X, depth)
		}
	case *ast.StarExpr:
		return sc.exprType(e.X, depth)
	case *ast.CompositeLit:
		return e.Type
	case *ast.TypeAssertExpr:
		return e.Type
	case *ast.SliceExpr:
		return sc.exprType(e.X, depth)
	case *ast.IndexExpr:
		return elemOf(sc.exprType(e.X, depth))
	case *ast.CallExpr:
		if id, ok := e.Fun.(*ast.Ident); ok && (id.Name == "new" || id.Name == "make") && len(e.Args) > 0 {
			return e.Args[0]
		}
	case *ast.Ident:
		if d, ok := sc.pick(e.Name, e.Pos()-1, e.Pos()-1); ok {
			return sc.typeOf(d, depth+1)
		}
	}
	return nil
}

// elemOf is the element type of a slice, array, map or channel type.
func elemOf(t ast.Expr) ast.Expr {
	switch t := t.(type) {
	case *ast.ArrayType:
		return t.Elt
	case *ast.MapType:
		return t.Value
	case *ast.ChanType:
		return t.Value
	case *ast.Ellipsis:
		return t.Elt
	case *ast.StarExpr:
		return elemOf(t.X)
	case *ast.ParenExpr:
		return elemOf(t.X)
	}
	return nil
}

// keyOf is the key type of a map type.
func keyOf(t ast.Expr) ast.Expr {
	switch t := t.(type) {
	case *ast.MapType:
		return t.Key
	case *ast.StarExpr:
		return keyOf(t.X)
	case *ast.ParenExpr:
		return keyOf(t.X)
	}
	return nil
}

// valueTypes returns the written types the variable name can have at the
// clicked line. declared is true when name is declared in this file at all
// (so it is a value, not a package) and scoped when a declaration is in scope
// at the clicked line; a nil types with declared true means the type could not
// be read.
func (sc *goScope) valueTypes(name string) (types []ast.Expr, declared, scoped bool) {
	if sc.lineLo != token.NoPos {
		if d, ok := sc.pick(name, sc.lineLo, sc.lineHi); ok {
			if t := sc.typeOf(d, 0); t != nil {
				return []ast.Expr{t}, true, !d.pkgLevel
			}
			return nil, true, !d.pkgLevel
		}
	}
	// No line, or the line (from a changed file) matched no declaration: take
	// every declaration of the name in the file.
	seen := map[string]bool{}
	for _, d := range sc.decls[name] {
		declared = true
		t := sc.typeOf(d, 0)
		if t == nil {
			continue
		}
		key := exprKey(t)
		if !seen[key] {
			seen[key] = true
			types = append(types, t)
		}
	}
	return types, declared, false
}

// exprKey is a string that tells two written types apart.
func exprKey(t ast.Expr) string {
	var b strings.Builder
	ast.Inspect(t, func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok {
			b.WriteString(id.Name)
			b.WriteByte('.')
		}
		return true
	})
	return b.String()
}

// localDeclGate is a cheap test, on the raw text, of whether name could be
// declared as a variable in src. It saves parsing the file for every
// `pkg.Name` click just to check that nothing shadows the import.
func localDeclGate(src []byte, name string) bool {
	q := regexp.QuoteMeta(name)
	// `var q`, `q :=` (also `a, q :=`), a parameter `(q T` or `, q T`, and a
	// range variable.
	re := regexp.MustCompile(`(?m)\bvar\s+` + q + `\b|(?:\b|,\s*)` + q + `\s*(?:,\s*[A-Za-z_]\w*\s*)*:=|[(,]\s*` + q + `\s+[\w*\[.]|\bfor\s+(?:\w+\s*,\s*)?` + q + `\b`)
	return re.Match(src)
}

// valueResult is what the type of a variable of the clicked file says about
// `x.Name`.
type valueResult struct {
	declared bool     // x is declared as a variable somewhere in this file
	scoped   bool     // ... and a declaration of it is in scope at the clicked line
	hits     []defHit // the member found on that type
	external string   // the import path of a type outside the workspace
}

// valueMember looks up sym as a member of the type of the variable qual, which
// is written at line (0 if unknown) of a Go file in fromDir with source src.
func (s *Server) valueMember(ctx context.Context, root string, files []FileEntry, table *goModTable, fromDir string, src []byte, qual, sym string, line int) valueResult {
	fset := token.NewFileSet()
	file, _ := parser.ParseFile(fset, "", src, parser.SkipObjectResolution)
	if file == nil || file.Name == nil || file.Name.Name == "" {
		return valueResult{}
	}
	sc := newGoScope(fset, file, line)
	types, declared, scoped := sc.valueTypes(qual)
	res := valueResult{declared: declared, scoped: scoped}
	if len(types) == 0 {
		return res
	}
	imports := goFileImports(file)
	l := &memberLookup{ctx: ctx, s: s, root: root, files: files, table: table, name: sym, seen: map[goTypeLoc]bool{}}
	for _, t := range types {
		ref, ok := goTypeRefOf(t)
		if !ok {
			continue
		}
		if ref.Qual == "" {
			l.find(goTypeLoc{fromDir, file.Name.Name, ref.Name}, true, 0)
			if len(l.hits) == 0 {
				// A dot import may bring the type in without a qualifier.
				for _, im := range imports {
					if im.Alias != "." {
						continue
					}
					if dir, ok := table.dirFor(im.Path); ok {
						l.find(goTypeLoc{dir, declaredPkgName(root, files, dir), ref.Name}, true, 0)
					}
				}
			}
			continue
		}
		loc, ext, ok := l.locate(imports, ref)
		if !ok {
			if ext != "" && l.external == "" {
				l.external = ext
			}
			continue
		}
		l.find(loc, true, 0)
	}
	res.hits, res.external = l.hits, l.external
	return res
}
