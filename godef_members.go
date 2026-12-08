package main

import (
	"bytes"
	"container/list"
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
)

// Go members: where `x.Name` is declared once the type of x is known.
//
// A package directory is read with go/parser, one file at a time, and each
// file is reduced to a small summary: the struct fields, interface methods and
// embedded types of its type declarations, and the methods declared on each
// receiver type. The summaries sit in a small LRU keyed by file, so a second
// lookup in the same package reads nothing but file metadata. No type
// checker runs and nothing outside the files of that one package is parsed.

const (
	// summaryCacheFiles bounds how many file summaries are kept.
	summaryCacheFiles = 256
	// maxTypeHops bounds how many aliases and embedded types one lookup follows.
	maxTypeHops = 4
	// memberTextMax caps the declaring line kept with a member.
	memberTextMax = 400
)

// goMember is a field or method declaration.
type goMember struct {
	Line int    // 1-based
	Col  int    // byte offset of the name in Text
	Text string // the declaring line, capped at memberTextMax
}

// goTypeRef names a type as written: Qual is the package qualifier of
// `pkg.Name`, "" for a type of the same package.
type goTypeRef struct {
	Qual string
	Name string
}

// goTypeInfo is what one type declaration offers to a selector.
type goTypeInfo struct {
	members map[string]goMember // struct fields (an embedded one under its type name) and interface methods
	embeds  []goTypeRef         // embedded types: their members are promoted
	// alias is the type named by `type T = X` or `type T X`; isAlias is true
	// for the first form, where T also has the methods of X.
	alias   *goTypeRef
	isAlias bool
}

// goFileSummary is what a lookup keeps of one Go file.
type goFileSummary struct {
	pkg     string
	imports []goImport
	types   map[string]*goTypeInfo
	methods map[string]map[string]goMember // receiver type -> method name
	size    int64
	mtime   time.Time
}

// predeclaredTypes never have a declaration to find.
var predeclaredTypes = map[string]bool{
	"bool": true, "byte": true, "complex64": true, "complex128": true, "error": true,
	"float32": true, "float64": true, "int": true, "int8": true, "int16": true,
	"int32": true, "int64": true, "rune": true, "string": true, "uint": true,
	"uint8": true, "uint16": true, "uint32": true, "uint64": true, "uintptr": true,
	"any": true, "comparable": true,
}

// goTypeIdent is the identifier that names the type in e, past pointers,
// parentheses and type arguments: the `T` of `*pkg.T[int]`.
func goTypeIdent(e ast.Expr) (qual string, id *ast.Ident, ok bool) {
	for {
		switch t := e.(type) {
		case *ast.StarExpr:
			e = t.X
		case *ast.ParenExpr:
			e = t.X
		case *ast.IndexExpr:
			e = t.X
		case *ast.IndexListExpr:
			e = t.X
		case *ast.Ident:
			if t.Name == "_" || predeclaredTypes[t.Name] {
				return "", nil, false
			}
			return "", t, true
		case *ast.SelectorExpr:
			if x, isIdent := t.X.(*ast.Ident); isIdent {
				return x.Name, t.Sel, true
			}
			return "", nil, false
		default:
			return "", nil, false
		}
	}
}

// goTypeRefOf is goTypeIdent without the identifier.
func goTypeRefOf(e ast.Expr) (goTypeRef, bool) {
	q, id, ok := goTypeIdent(e)
	if !ok {
		return goTypeRef{}, false
	}
	return goTypeRef{Qual: q, Name: id.Name}, true
}

// lineStarts returns the byte offset of the start of each line of data.
func lineStarts(data []byte) []int {
	starts := []int{0}
	for i, c := range data {
		if c == '\n' {
			starts = append(starts, i+1)
		}
	}
	return starts
}

// summarizeGo parses one Go file and keeps what member lookups need. It
// returns nil when the file has no usable package clause. A file that does
// not parse completely (the agent is mid-edit) still yields what parsed.
func summarizeGo(data []byte) *goFileSummary {
	fset := token.NewFileSet()
	f, _ := parser.ParseFile(fset, "", data, parser.SkipObjectResolution)
	if f == nil || f.Name == nil || f.Name.Name == "" {
		return nil
	}
	starts := lineStarts(data)
	member := func(id *ast.Ident) goMember {
		p := fset.Position(id.Pos())
		if p.Line < 1 || p.Line > len(starts) {
			return goMember{}
		}
		lo := starts[p.Line-1]
		hi := len(data)
		if p.Line < len(starts) {
			hi = starts[p.Line] - 1
		}
		text := bytes.TrimRight(data[lo:hi], "\r")
		col := p.Column - 1
		if len(text) > memberTextMax {
			text = text[:memberTextMax]
		}
		return goMember{Line: p.Line, Col: min(col, len(text)), Text: string(text)}
	}
	sum := &goFileSummary{
		pkg:     f.Name.Name,
		imports: goFileImports(f),
		types:   map[string]*goTypeInfo{},
		methods: map[string]map[string]goMember{},
	}
	for _, d := range f.Decls {
		switch d := d.(type) {
		case *ast.GenDecl:
			if d.Tok != token.TYPE {
				continue
			}
			for _, sp := range d.Specs {
				if ts, ok := sp.(*ast.TypeSpec); ok {
					sum.types[ts.Name.Name] = summarizeType(ts, member)
				}
			}
		case *ast.FuncDecl:
			if d.Recv == nil || len(d.Recv.List) == 0 || d.Name == nil {
				continue
			}
			ref, ok := goTypeRefOf(d.Recv.List[0].Type)
			if !ok || ref.Qual != "" {
				continue
			}
			if sum.methods[ref.Name] == nil {
				sum.methods[ref.Name] = map[string]goMember{}
			}
			sum.methods[ref.Name][d.Name.Name] = member(d.Name)
		}
	}
	return sum
}

// goFileImports reads the imports of an already parsed file.
func goFileImports(f *ast.File) []goImport {
	var out []goImport
	for _, s := range f.Imports {
		p := strings.Trim(s.Path.Value, "\"`")
		imp := goImport{Path: p}
		if s.Name != nil {
			imp.Alias = s.Name.Name
		}
		out = append(out, imp)
	}
	return out
}

func summarizeType(ts *ast.TypeSpec, member func(*ast.Ident) goMember) *goTypeInfo {
	ti := &goTypeInfo{members: map[string]goMember{}}
	switch t := ts.Type.(type) {
	case *ast.StructType:
		for _, fl := range t.Fields.List {
			if len(fl.Names) == 0 { // embedded
				if q, id, ok := goTypeIdent(fl.Type); ok {
					ti.members[id.Name] = member(id)
					ti.embeds = append(ti.embeds, goTypeRef{Qual: q, Name: id.Name})
				}
				continue
			}
			for _, n := range fl.Names {
				ti.members[n.Name] = member(n)
			}
		}
	case *ast.InterfaceType:
		for _, fl := range t.Methods.List {
			if len(fl.Names) == 0 { // an embedded interface
				if ref, ok := goTypeRefOf(fl.Type); ok {
					ti.embeds = append(ti.embeds, ref)
				}
				continue
			}
			for _, n := range fl.Names {
				ti.members[n.Name] = member(n)
			}
		}
	default:
		if ref, ok := goTypeRefOf(ts.Type); ok {
			ti.alias, ti.isAlias = &ref, ts.Assign.IsValid()
		}
	}
	return ti
}

// summaryLRU keeps the most recently used file summaries. A summary is only
// returned for a file whose size and modification time are those it was made
// from.
type summaryLRU struct {
	mu sync.Mutex
	ll *list.List
	m  map[string]*list.Element
}

type lruEntry struct {
	path string
	sum  *goFileSummary
}

func (c *summaryLRU) get(path string, size int64, mtime time.Time) *goFileSummary {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.m[path]
	if !ok {
		return nil
	}
	s := e.Value.(*lruEntry).sum
	if s.size != size || !s.mtime.Equal(mtime) {
		c.ll.Remove(e)
		delete(c.m, path)
		return nil
	}
	c.ll.MoveToFront(e)
	return s
}

func (c *summaryLRU) put(path string, s *goFileSummary, limit int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.m == nil {
		c.m, c.ll = map[string]*list.Element{}, list.New()
	}
	if e, ok := c.m[path]; ok {
		e.Value.(*lruEntry).sum = s
		c.ll.MoveToFront(e)
		return
	}
	c.m[path] = c.ll.PushFront(&lruEntry{path, s})
	for c.ll.Len() > limit {
		last := c.ll.Back()
		c.ll.Remove(last)
		delete(c.m, last.Value.(*lruEntry).path)
	}
}

func (c *summaryLRU) len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ll == nil {
		return 0
	}
	return c.ll.Len()
}

// pkgFile is one file of a package with its summary.
type pkgFile struct {
	path string
	dir  string
	sum  *goFileSummary
}

// packageFiles summarises the Go files of dir that belong to package pkg
// ("" for any) and mention typeName at all. Summaries come from the cache when
// the file is unchanged.
func (c *defCache) packageFiles(ctx context.Context, root string, dirFiles []FileEntry, dir, pkg, typeName string) []pkgFile {
	var todo []FileEntry
	for _, f := range dirFiles {
		if strings.HasSuffix(f.Path, ".go") && f.Size > 0 && f.Size <= searchFileCap {
			todo = append(todo, f)
		}
	}
	if len(todo) == 0 {
		return nil
	}
	needle := []byte(typeName)
	var (
		mu   sync.Mutex
		out  []pkgFile
		wg   sync.WaitGroup
		jobs = make(chan FileEntry)
	)
	workers := min(runtime.NumCPU(), max(len(todo)/4, 1), 8)
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for f := range jobs {
				if ctx.Err() != nil {
					continue
				}
				abs := filepath.Join(root, filepath.FromSlash(f.Path))
				fi, err := os.Stat(abs)
				if err != nil {
					continue
				}
				sum := c.sums.get(f.Path, fi.Size(), fi.ModTime())
				if sum == nil {
					data, err := os.ReadFile(abs)
					if err != nil || !bytes.Contains(data, needle) {
						continue
					}
					if sum = summarizeGo(data); sum == nil {
						continue
					}
					sum.size, sum.mtime = fi.Size(), fi.ModTime()
					c.sums.put(f.Path, sum, summaryCacheFiles)
				}
				if pkg != "" && sum.pkg != pkg {
					continue
				}
				mu.Lock()
				out = append(out, pkgFile{f.Path, dir, sum})
				mu.Unlock()
			}
		}()
	}
	for _, f := range todo {
		if ctx.Err() != nil {
			break
		}
		jobs <- f
	}
	close(jobs)
	wg.Wait()
	sort.Slice(out, func(i, j int) bool { return out[i].path < out[j].path })
	return out
}

// goTypeLoc is a type found: the directory and package that declare it.
type goTypeLoc struct {
	dir, pkg, name string
}

// memberLookup finds one member name on types, following embedding and
// aliases a few hops.
type memberLookup struct {
	ctx   context.Context
	s     *Server
	root  string
	files []FileEntry
	table *goModTable
	name  string

	seen     map[goTypeLoc]bool
	hits     []defHit
	external string // an import path outside the workspace the search reached
}

func (l *memberLookup) hit(path string, m goMember, method bool) {
	b := []byte(m.Text)
	mt := snip(b, m.Col, m.Col+len(l.name))
	mt.Line, mt.Def = m.Line, true
	l.hits = append(l.hits, defHit{Path: path, Match: mt, method: method})
}

// find looks for l.name on type loc. directMethods says methods declared on
// loc itself count (they do not when loc was reached through `type T U`).
func (l *memberLookup) find(loc goTypeLoc, directMethods bool, depth int) {
	if depth > maxTypeHops || l.seen[loc] || l.ctx.Err() != nil {
		return
	}
	l.seen[loc] = true
	pkgs := l.s.defs.packageFiles(l.ctx, l.root, filesIn(l.files, loc.dir), loc.dir, loc.pkg, loc.name)
	found := false
	for _, pf := range pkgs {
		if ti := pf.sum.types[loc.name]; ti != nil {
			if m, ok := ti.members[l.name]; ok {
				l.hit(pf.path, m, false)
				found = true
			}
		}
		if directMethods {
			if m, ok := pf.sum.methods[loc.name][l.name]; ok {
				l.hit(pf.path, m, true)
				found = true
			}
		}
	}
	if found {
		return
	}
	for _, pf := range pkgs {
		ti := pf.sum.types[loc.name]
		if ti == nil {
			continue
		}
		if ti.alias != nil {
			l.follow(pf, *ti.alias, ti.isAlias, depth+1)
		}
		for _, e := range ti.embeds {
			l.follow(pf, e, true, depth+1)
		}
	}
}

// follow continues the search on a type that file pf names.
func (l *memberLookup) follow(pf pkgFile, ref goTypeRef, directMethods bool, depth int) {
	if ref.Qual == "" {
		l.find(goTypeLoc{pf.dir, pf.sum.pkg, ref.Name}, directMethods, depth)
		return
	}
	loc, ext, ok := l.locate(pf.sum.imports, ref)
	if !ok {
		if ext != "" && l.external == "" {
			l.external = ext
		}
		return
	}
	l.find(loc, directMethods, depth)
}

// locate maps a qualified type to the workspace directory and package that
// declare it. When the package is not in the workspace, ext is its import
// path.
func (l *memberLookup) locate(imports []goImport, ref goTypeRef) (loc goTypeLoc, ext string, ok bool) {
	ip, found := resolveQual(l.root, l.files, l.table, imports, ref.Qual)
	if !found {
		return goTypeLoc{}, "", false
	}
	dir, inWS := l.table.dirFor(ip)
	if !inWS || len(filesIn(l.files, dir)) == 0 {
		return goTypeLoc{}, ip, false
	}
	return goTypeLoc{dir, declaredPkgName(l.root, l.files, dir), ref.Name}, "", true
}

// goMemberHits returns the struct fields and interface methods named sym that
// the Go file data declares, from a parse. It is what the workspace-wide
// fallback uses for files that look like they declare such a member.
func goMemberHits(p string, data []byte, sym string) []defHit {
	sum := summarizeGo(data)
	if sum == nil {
		return nil
	}
	l := &memberLookup{name: sym}
	for _, ti := range sum.types {
		if m, ok := ti.members[sym]; ok {
			l.hit(p, m, true)
		}
	}
	sort.Slice(l.hits, func(i, j int) bool { return l.hits[i].Line < l.hits[j].Line })
	return l.hits
}

// memberLineRe returns a regexp that cheaply spots a line that may declare a
// struct field, an embedded type or an interface method called sym: the name
// at the start of an indented line, followed by a type, a tag or nothing, and
// not by an assignment, a call on it or a selector. It only decides which
// files are worth a parse.
func memberLineRe(sym string) *regexp.Regexp {
	q := regexp.QuoteMeta(sym)
	return regexp.MustCompile(`(?m)^[ \t]+(?:[A-Za-z_]\w*[ \t]*,[ \t]*)*\*?(?:\w+\.)?` + q + `\b[ \t]*(?:$|[\w*\[(\x60"/{<]|,)`)
}

// mergeHits adds the hits of b that a does not already have on the same line.
func mergeHits(a, b []defHit) []defHit {
	for _, h := range b {
		dup := false
		for _, e := range a {
			if e.Line == h.Line && e.Path == h.Path {
				dup = true
				break
			}
		}
		if !dup {
			a = append(a, h)
		}
	}
	return a
}
