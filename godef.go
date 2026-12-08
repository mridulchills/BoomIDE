package main

import (
	"bytes"
	"context"
	"go/parser"
	"go/token"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"px0/internal/symbols"
)

// Context-aware go-to-definition for the terminal UI.
//
// handleDef without a `from` file is a plain whole-word search. With `from`
// (the file the reviewer clicked in) the answer is ranked the way an IDE would
// rank it without a language server: a `pkg.Sym` call is mapped through the
// clicked file's imports and the go.mod module paths to one directory and
// searched there; anything else is searched in the clicked file's directory,
// then its module, then the rest of the workspace. Nothing here starts a
// process or keeps more than the small module table below.

const (
	// defLimit bounds how many declarations one lookup returns.
	defLimit = 50
	// defScanLimit stops a workspace scan once this many declaring files
	// were found; it counts files that declare the name, not files that
	// mention it, so a very common name no longer starves the scan.
	defScanLimit = 400
)

// Where a candidate came from, best first.
const (
	tierImport    = iota // the directory the clicked file's import points at
	tierDir              // the clicked file's own directory
	tierModule           // the clicked file's module
	tierWorkspace        // everywhere else
)

// defHit is one declaration. The embedded Match keeps the JSON shape of the
// plain /api/def answer.
type defHit struct {
	Path string `json:"path"`
	Match
	tier   int
	method bool // a member reached through a selector: a method (has a receiver) or a field
}

// defAnswer is what a context-aware lookup returns.
type defAnswer struct {
	Defs []defHit
	// Scope says how the answer was found: "import", "dir", "module",
	// "workspace", or "external" when the name belongs to a package outside
	// the workspace (the standard library or a dependency).
	Scope string
	// Note names the external package for Scope "external".
	Note string
}

// goMod is one go.mod found in the workspace.
type goMod struct {
	Dir  string // workspace-relative directory, "" for the root
	Path string // module path
}

// goModTable maps module paths to directories.
type goModTable struct {
	mods []goMod // sorted by Dir length, longest first, for "which module holds this file"
}

// defCache holds what is worth keeping between lookups: the module table,
// rebuilt when the index is rebuilt or the file count changes, and a small LRU
// of Go file summaries (see godef_members.go).
type defCache struct {
	mu    sync.Mutex
	stamp time.Time
	n     int
	table *goModTable

	sums summaryLRU
}

func (c *defCache) modules(ix *Index) *goModTable {
	n, built, _ := ix.Stats()
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.table != nil && c.n == n && c.stamp.Equal(built) {
		return c.table
	}
	c.table = loadGoMods(ix.Root(), ix.Files())
	c.n, c.stamp = n, built
	return c.table
}

// loadGoMods reads every go.mod in files: the module line, and local replace
// directives for modules that no go.mod of the workspace declares itself.
func loadGoMods(root string, files []FileEntry) *goModTable {
	t := &goModTable{}
	have := map[string]bool{}
	type repl struct{ old, dir string }
	var repls []repl
	for _, f := range files {
		if f.Name != "go.mod" {
			continue
		}
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(f.Path)))
		if err != nil {
			continue
		}
		dir := path.Dir(f.Path)
		if dir == "." {
			dir = ""
		}
		mod, rs := parseGoMod(string(data))
		if mod != "" && !have[mod] {
			have[mod] = true
			t.mods = append(t.mods, goMod{Dir: dir, Path: mod})
		}
		for _, r := range rs {
			repls = append(repls, repl{r[0], path.Clean(path.Join(dir, r[1]))})
		}
	}
	for _, r := range repls {
		if r.dir == ".." || strings.HasPrefix(r.dir, "../") || have[r.old] {
			continue
		}
		have[r.old] = true
		d := r.dir
		if d == "." {
			d = ""
		}
		t.mods = append(t.mods, goMod{Dir: d, Path: r.old})
	}
	sort.SliceStable(t.mods, func(i, j int) bool { return len(t.mods[i].Dir) > len(t.mods[j].Dir) })
	return t
}

// parseGoMod returns the module path and the local replace directives
// (module path, relative directory) of one go.mod. It reads only what it
// needs and ignores everything else.
func parseGoMod(src string) (module string, repl [][2]string) {
	inReplace := false
	for _, line := range strings.Split(src, "\n") {
		if i := strings.Index(line, "//"); i >= 0 {
			line = line[:i]
		}
		line = strings.TrimSpace(line)
		switch {
		case line == "":
		case inReplace && line == ")":
			inReplace = false
		case inReplace:
			if r, ok := parseReplace(line); ok {
				repl = append(repl, r)
			}
		case strings.HasPrefix(line, "module"):
			rest := strings.TrimSpace(strings.TrimPrefix(line, "module"))
			if rest != "" && !strings.HasPrefix(rest, "(") {
				module = strings.Trim(rest, "\"`")
			}
		case strings.HasPrefix(line, "replace") && strings.HasSuffix(line, "("):
			inReplace = true
		case strings.HasPrefix(line, "replace"):
			if r, ok := parseReplace(strings.TrimSpace(strings.TrimPrefix(line, "replace"))); ok {
				repl = append(repl, r)
			}
		}
	}
	return module, repl
}

// parseReplace reads "old [version] => new [version]" and keeps it when new
// is a local path.
func parseReplace(s string) ([2]string, bool) {
	l, r, ok := strings.Cut(s, "=>")
	if !ok {
		return [2]string{}, false
	}
	lf, rf := strings.Fields(l), strings.Fields(r)
	if len(lf) == 0 || len(rf) == 0 {
		return [2]string{}, false
	}
	target := strings.Trim(rf[0], "\"`")
	if !strings.HasPrefix(target, "./") && !strings.HasPrefix(target, "../") && target != "." && target != ".." {
		return [2]string{}, false
	}
	return [2]string{strings.Trim(lf[0], "\"`"), target}, true
}

// dirFor maps an import path to a workspace directory: the longest module
// path that prefixes it, plus the rest. ok is false when no module of the
// workspace holds the path (the standard library, a dependency).
func (t *goModTable) dirFor(importPath string) (string, bool) {
	best := -1
	for i, m := range t.mods {
		if importPath == m.Path || strings.HasPrefix(importPath, m.Path+"/") {
			if best < 0 || len(m.Path) > len(t.mods[best].Path) {
				best = i
			}
		}
	}
	if best < 0 {
		return "", false
	}
	m := t.mods[best]
	rest := strings.TrimPrefix(strings.TrimPrefix(importPath, m.Path), "/")
	return path.Join(m.Dir, rest), true
}

// moduleDirOf returns the directory of the module that holds file, or "" and
// false when no go.mod above it is known.
func (t *goModTable) moduleDirOf(file string) (string, bool) {
	for _, m := range t.mods { // longest Dir first
		if m.Dir == "" || strings.HasPrefix(file, m.Dir+"/") {
			return m.Dir, true
		}
	}
	return "", false
}

// goImport is one import of a Go file.
type goImport struct {
	Alias string // "", a name, "." or "_"
	Path  string
}

// goImports reads the import block of a Go file. It stops at the end of the
// imports, so the cost does not depend on the size of the file.
func goImports(src []byte) []goImport {
	f, err := parser.ParseFile(token.NewFileSet(), "", src, parser.ImportsOnly|parser.SkipObjectResolution)
	if f == nil {
		_ = err
		return nil
	}
	var out []goImport
	for _, s := range f.Imports {
		p, err := strconv.Unquote(s.Path.Value)
		if err != nil {
			continue
		}
		imp := goImport{Path: p}
		if s.Name != nil {
			imp.Alias = s.Name.Name
		}
		out = append(out, imp)
	}
	return out
}

var versionSuffix = regexp.MustCompile(`^v[0-9]+$`)

// guessPkgName is the name a package imported from p usually has: the last
// element, past a /vN suffix, without a go- prefix or .vN, -go suffix.
func guessPkgName(p string) string {
	parts := strings.Split(p, "/")
	last := parts[len(parts)-1]
	if versionSuffix.MatchString(last) && len(parts) > 1 {
		last = parts[len(parts)-2]
	}
	if i := strings.Index(last, ".v"); i > 0 && versionSuffix.MatchString(last[i+1:]) {
		last = last[:i]
	}
	last = strings.TrimPrefix(last, "go-")
	last = strings.TrimSuffix(last, "-go")
	return strings.NewReplacer("-", "_", ".", "_").Replace(last)
}

var packageClause = regexp.MustCompile(`(?m)^package\s+([A-Za-z_][A-Za-z0-9_]*)`)

// declaredPkgName reads the package name a workspace directory declares, from
// the first Go file that has one.
func declaredPkgName(root string, files []FileEntry, dir string) string {
	for _, f := range filesIn(files, dir) {
		if !strings.HasSuffix(f.Path, ".go") || strings.HasSuffix(f.Path, "_test.go") {
			continue
		}
		fh, err := os.Open(filepath.Join(root, filepath.FromSlash(f.Path)))
		if err != nil {
			continue
		}
		buf := make([]byte, 4096)
		n, _ := fh.Read(buf)
		fh.Close()
		if m := packageClause.FindSubmatch(buf[:n]); m != nil {
			return string(m[1])
		}
	}
	return ""
}

// filesIn returns the files directly in dir ("" is the root), from the sorted
// index list. Files in subdirectories are not included.
func filesIn(files []FileEntry, dir string) []FileEntry {
	under := filesUnder(files, dir)
	prefix := ""
	if dir != "" {
		prefix = dir + "/"
	}
	out := make([]FileEntry, 0, len(under))
	for _, f := range under {
		if !strings.Contains(f.Path[len(prefix):], "/") {
			out = append(out, f)
		}
	}
	return out
}

// filesUnder returns the files at or below dir ("" is everything) from the
// sorted index list, without copying.
func filesUnder(files []FileEntry, dir string) []FileEntry {
	if dir == "" {
		return files
	}
	prefix := dir + "/"
	lo := sort.Search(len(files), func(i int) bool { return files[i].Path >= prefix })
	hi := lo + sort.Search(len(files)-lo, func(i int) bool { return !strings.HasPrefix(files[lo+i].Path, prefix) })
	return files[lo:hi]
}

// resolveQual finds which import the qualifier names. found is false when the
// qualifier is not an import (a variable, so the call is a method call).
func resolveQual(root string, files []FileEntry, t *goModTable, imports []goImport, qual string) (importPath string, found bool) {
	for _, im := range imports { // an explicit alias is exact; a blank one names nothing
		if im.Alias == qual && im.Alias != "_" {
			return im.Path, true
		}
	}
	for _, im := range imports {
		if im.Alias == "" && guessPkgName(im.Path) == qual {
			return im.Path, true
		}
	}
	// A package whose name differs from its directory: ask the directory.
	for _, im := range imports {
		if im.Alias != "" {
			continue
		}
		if dir, ok := t.dirFor(im.Path); ok && declaredPkgName(root, files, dir) == qual {
			return im.Path, true
		}
	}
	return "", false
}

// resolveDefFrom answers a context-aware definition lookup: sym, optionally
// written as qual.sym, clicked in the workspace file from.
func (s *Server) resolveDefFrom(ctx context.Context, sym, qual, from string) (defAnswer, error) {
	return s.resolveDefAt(ctx, sym, qual, from, 0)
}

// resolveDefAt is resolveDefFrom for a name clicked at line (1-based, 0 when
// unknown) of from. The line tells which variable `x` of `x.sym` is meant.
func (s *Server) resolveDefAt(ctx context.Context, sym, qual, from string, line int) (defAnswer, error) {
	root := s.ix.Root()
	files := s.ix.Files()
	table := s.defs.modules(s.ix)
	fromDir := path.Dir(from)
	if fromDir == "." {
		fromDir = ""
	}
	isGo := strings.HasSuffix(from, ".go")
	fromTest := strings.HasSuffix(from, "_test.go")

	var (
		imports []goImport
		src     []byte
	)
	if isGo {
		if data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(from))); err == nil {
			src = data
			imports = goImports(data)
		}
	}

	methodCall := false
	if qual != "" && isGo {
		ip, isImport := "", false
		if qual != "_" {
			ip, isImport = resolveQual(root, files, table, imports, qual)
		}
		// x.Name where x is a variable of the clicked file: read its type
		// there and look for Name on that type. A variable may also share
		// its name with an import, so one declared at the clicked line wins.
		if qual != "_" && src != nil && (!isImport || line > 0 && localDeclGate(src, qual)) {
			val := s.valueMember(ctx, root, files, table, fromDir, src, qual, sym, line)
			if err := ctx.Err(); err != nil {
				return defAnswer{}, err
			}
			if isImport && val.scoped {
				isImport = false
			}
			if !isImport {
				switch {
				case len(val.hits) > 0:
					return finish(val.hits, "type", tierImport, sym, fromTest), nil
				case val.external != "":
					return defAnswer{Scope: "external", Note: val.external}, nil
				}
			}
		}
		if isImport {
			dir, inWS := table.dirFor(ip)
			if !inWS || len(filesIn(files, dir)) == 0 {
				return defAnswer{Scope: "external", Note: ip}, nil
			}
			hits, err := scanDecls(ctx, root, filesIn(files, dir), sym, defLimit, false)
			if err != nil {
				return defAnswer{}, err
			}
			hits = keep(hits, func(h defHit) bool { return !h.method }) // pkg.Sym is never a method
			if len(hits) > 0 {
				return finish(hits, "import", tierImport, sym, fromTest), nil
			}
			// The package may declare it in a file the index skipped; do not
			// guess elsewhere, the qualifier named a package.
			return defAnswer{Scope: "import"}, nil
		}
		methodCall = true // x.Name where x is not an import: a method or field
	} else if qual != "" {
		methodCall = true
	}

	var all []defHit
	seen := map[string]bool{}
	add := func(hits []defHit, tier int) {
		for _, h := range hits {
			k := h.Path + ":" + strconv.Itoa(h.Line)
			if seen[k] {
				continue
			}
			seen[k] = true
			h.tier = tier
			all = append(all, h)
		}
	}
	notMethod := func(h defHit) bool { return !h.method }
	// Dot imports bring names in without a qualifier.
	if !methodCall {
		for _, im := range imports {
			if im.Alias != "." {
				continue
			}
			if dir, ok := table.dirFor(im.Path); ok {
				hits, err := scanDecls(ctx, root, filesIn(files, dir), sym, defLimit, false)
				if err != nil {
					return defAnswer{}, err
				}
				add(keep(hits, notMethod), tierDir)
			}
		}
	}
	// A selector on a value may name a struct field, which the declaration
	// scan only recognises when asked.
	members := methodCall && isGo
	hits, err := scanDecls(ctx, root, filesIn(files, fromDir), sym, defLimit, members)
	if err != nil {
		return defAnswer{}, err
	}
	add(hits, tierDir)
	// A plain name stops at the first level that knows it. A method call is
	// ambiguous by nature, so it gathers every level and lets the picker show
	// them best first.
	if isGo && (len(all) == 0 || methodCall) {
		if modDir, ok := table.moduleDirOf(from); ok {
			hits, err := scanDecls(ctx, root, filesUnder(files, modDir), sym, defScanLimit, members)
			if err != nil {
				return defAnswer{}, err
			}
			add(hits, tierModule)
		}
	}
	if len(all) == 0 || methodCall {
		hits, err := scanDecls(ctx, root, files, sym, defScanLimit, members)
		if err != nil {
			return defAnswer{}, err
		}
		add(hits, tierWorkspace)
	}
	ans := finish(all, "", -1, sym, fromTest)
	if methodCall { // a method declaration is the likelier target of x.Name
		sort.SliceStable(ans.Defs, func(i, j int) bool {
			a, b := ans.Defs[i], ans.Defs[j]
			if a.tier != b.tier {
				return a.tier < b.tier
			}
			return a.method && !b.method
		})
	}
	if len(ans.Defs) > 0 {
		ans.Scope = [...]string{"import", "dir", "module", "workspace"}[ans.Defs[0].tier]
	}
	return ans, nil
}

func keep(hits []defHit, ok func(defHit) bool) []defHit {
	out := hits[:0]
	for _, h := range hits {
		if ok(h) {
			out = append(out, h)
		}
	}
	return out
}

// finish ranks hits and cuts the list. When tier >= 0 every hit gets it.
func finish(hits []defHit, scope string, tier int, sym string, fromTest bool) defAnswer {
	if tier >= 0 {
		for i := range hits {
			hits[i].tier = tier
		}
	}
	low := strings.ToLower(sym)
	echo := func(p string) bool { return strings.Contains(strings.ToLower(path.Base(p)), low) }
	isTest := func(p string) bool { return strings.HasSuffix(p, "_test.go") }
	sort.SliceStable(hits, func(i, j int) bool {
		a, b := hits[i], hits[j]
		switch {
		case a.tier != b.tier:
			return a.tier < b.tier
		case !fromTest && isTest(a.Path) != isTest(b.Path):
			return !isTest(a.Path)
		case echo(a.Path) != echo(b.Path):
			return echo(a.Path)
		case a.Path != b.Path:
			return a.Path < b.Path
		}
		return a.Line < b.Line
	})
	if len(hits) > defLimit {
		hits = hits[:defLimit]
	}
	return defAnswer{Defs: hits, Scope: scope}
}

// scanDecls reads files looking for declarations of sym, in parallel, and
// stops once limit files declared it. Only the declaring lines are kept. With
// members, Go files that may declare a struct field or interface method named
// sym are also parsed, and those members count as declarations.
func scanDecls(ctx context.Context, root string, files []FileEntry, sym string, limit int, members bool) ([]defHit, error) {
	if len(files) == 0 {
		return nil, ctx.Err()
	}
	needle := []byte(sym)
	q := regexp.QuoteMeta(sym)
	memberLine := memberLineRe(sym)
	var (
		mu      sync.Mutex
		out     []defHit
		found   int32
		wg      sync.WaitGroup
		jobs    = make(chan int, 256)
		famRes  sync.Map // family -> *regexp.Regexp (nil allowed)
		workers = min(runtime.NumCPU(), max(len(files)/16, 1))
	)
	famRe := func(fam string) *regexp.Regexp {
		if v, ok := famRes.Load(fam); ok {
			re, _ := v.(*regexp.Regexp)
			return re
		}
		re := symbols.CompileDeclFamily(fam, q)
		famRes.Store(fam, re)
		return re
	}
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			buf := &workBuf{}
			for i := range jobs {
				f := &files[i]
				if ctx.Err() != nil || int(atomic.LoadInt32(&found)) >= limit {
					continue
				}
				ext := strings.ToLower(filepath.Ext(f.Path))
				fam := symbols.FamilyFor(ext)
				if fam == "" || f.Size == 0 || f.Size > searchFileCap {
					continue
				}
				data, err := readInto(filepath.Join(root, filepath.FromSlash(f.Path)), &buf.read, f.Size)
				if err != nil || !bytes.Contains(data, needle) {
					buf.release()
					continue
				}
				var hits []defHit
				if fam == "go" {
					hits = goDeclHits(f.Path, data, sym)
					if members && memberLine.Match(data) {
						hits = mergeHits(hits, goMemberHits(f.Path, data, sym))
					}
				} else if re := famRe(fam); re != nil {
					hits = lineDeclHits(f.Path, data, needle, re)
				}
				buf.release()
				if len(hits) == 0 {
					continue
				}
				atomic.AddInt32(&found, 1)
				mu.Lock()
				out = append(out, hits...)
				mu.Unlock()
			}
		}()
	}
	for i := range files {
		if ctx.Err() != nil {
			break
		}
		jobs <- i
	}
	close(jobs)
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Path != out[j].Path {
			return out[i].Path < out[j].Path
		}
		return out[i].Line < out[j].Line
	})
	return out, nil
}

// lineDeclHits finds declaration lines with the family's regexp.
func lineDeclHits(p string, data, needle []byte, re *regexp.Regexp) []defHit {
	var out []defHit
	for n, start := 1, 0; start <= len(data); n++ {
		end := bytes.IndexByte(data[start:], '\n')
		lineEnd := len(data)
		if end >= 0 {
			lineEnd = start + end
		}
		line := data[start:lineEnd]
		if i := bytes.Index(line, needle); i >= 0 && re.Match(line) {
			m := snip(line, i, i+len(needle))
			m.Line, m.Def = n, true
			out = append(out, defHit{Path: p, Match: m})
		}
		if end < 0 {
			break
		}
		start = lineEnd + 1
	}
	return out
}

// Go declarations: a line scan that also understands the grouped form
// `const ( ... )`, `var ( ... )`, `type ( ... )`, which the one-regexp scan in
// the plain /api/def cannot tell from a struct field. No parse tree is built,
// so a 5 MB generated file costs one pass over its bytes.
var (
	goTopDecl   = regexp.MustCompile(`^(?:func\s+(\([^)]*\)\s*)?|type\s+|var\s+|const\s+)`)
	goBlockOpen = regexp.MustCompile(`^(?:var|const|type)\s*\(\s*(?://.*)?$`)
)

func goDeclHits(p string, data []byte, sym string) []defHit {
	needle := []byte(sym)
	var (
		out     []defHit
		inBlock bool
	)
	isIdent := func(c byte) bool {
		return c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= 0x80
	}
	// wordAt reports whether sym starts at line[i] as a whole word.
	wordAt := func(line []byte, i int) bool {
		if i < 0 || !bytes.HasPrefix(line[i:], needle) {
			return false
		}
		if i > 0 && isIdent(line[i-1]) {
			return false
		}
		j := i + len(needle)
		return j >= len(line) || !isIdent(line[j])
	}
	// nameList reports whether sym is among the comma-separated names that
	// start at line[i] (as in `var a, b = ...`), returning its offset.
	nameList := func(line []byte, i int) (int, bool) {
		for i < len(line) {
			for i < len(line) && (line[i] == ' ' || line[i] == '\t') {
				i++
			}
			j := i
			for j < len(line) && isIdent(line[j]) {
				j++
			}
			if j == i {
				return 0, false
			}
			if wordAt(line, i) && j-i == len(needle) {
				return i, true
			}
			for j < len(line) && (line[j] == ' ' || line[j] == '\t') {
				j++
			}
			if j >= len(line) || line[j] != ',' {
				return 0, false
			}
			i = j + 1
		}
		return 0, false
	}
	emit := func(n int, line []byte, at int, method bool) {
		m := snip(line, at, at+len(needle))
		m.Line, m.Def = n, true
		out = append(out, defHit{Path: p, Match: m, method: method})
	}
	for n, start := 1, 0; start <= len(data); n++ {
		end := bytes.IndexByte(data[start:], '\n')
		lineEnd := len(data)
		if end >= 0 {
			lineEnd = start + end
		}
		line := bytes.TrimRight(data[start:lineEnd], "\r")
		switch {
		case inBlock:
			if len(line) > 0 && line[0] == ')' {
				inBlock = false
			} else if len(line) > 1 && line[0] == '\t' && line[1] != '\t' && line[1] != '/' {
				if i, ok := nameList(line, 1); ok {
					emit(n, line, i, false)
				}
			}
		case len(line) > 0 && line[0] != ' ' && line[0] != '\t' && line[0] != '/':
			if goBlockOpen.Match(line) {
				inBlock = true
				break
			}
			loc := goTopDecl.FindSubmatchIndex(line)
			if loc == nil {
				break
			}
			kw := line[:loc[1]]
			rest := loc[1]
			if bytes.HasPrefix(kw, []byte("func")) {
				method := loc[2] >= 0
				if wordAt(line, rest) {
					emit(n, line, rest, method)
				}
			} else if i, ok := nameList(line, rest); ok {
				emit(n, line, i, false)
			}
		}
		if end < 0 {
			break
		}
		start = lineEnd + 1
	}
	return out
}
