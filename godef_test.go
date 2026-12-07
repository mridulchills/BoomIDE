package main

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"px0/internal/tui/engine"
)

// defRepo builds a workspace from files and returns a server over it.
func defRepo(t *testing.T, files map[string]string) *Server {
	t.Helper()
	root := t.TempDir()
	for rel, body := range files {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ix := NewIndex(root)
	ix.Build()
	return NewServer(ix, nil)
}

// monorepo is a small stand-in for the shape of matiks-monorepo: several
// modules, sibling packages linked by replace, the same names declared in
// several places.
func monorepo() map[string]string {
	return map[string]string{
		"packages/tracing/go.mod": "module github.com/acme/tracing\n\ngo 1.22\n",
		"packages/tracing/trace.go": `package tracing

func Start(name string) {}

func Record(err error) {}

type Span struct{ Name string }

func (s *Span) End() {}

const (
	DefaultName = "x"
	Other       = 1
)

type (
	Option func(*Span)
	Hook   interface{ Fire() }
)

var Enabled, Verbose = true, false
`,
		"packages/logger/go.mod": "module github.com/acme/logger\n",
		"packages/logger/zlog/log.go": `package zlog

func Info(msg string) {}
`,
		"services/a/go.mod": "module github.com/acme/a\n\nrequire github.com/acme/tracing v0.0.0\n\nreplace github.com/acme/tracing => ../../packages/tracing\n",
		"services/a/main.go": `package main

import (
	"fmt"
	tr "github.com/acme/tracing"
	"github.com/acme/logger/zlog"
	"github.com/acme/a/internal/util"
)

func main() {
	tr.Start("x")
	zlog.Info("x")
	util.Helper()
	fmt.Println(run())
}
`,
		"services/a/run.go":             "package main\n\nfunc run() int { return 1 }\n",
		"services/a/internal/util/u.go": "package util\n\nfunc Helper() {}\n\nfunc (u *U) Start() {}\n\ntype U struct{}\n",
		// A second package that also declares Start: the import must pick.
		"services/b/go.mod":       "module github.com/acme/b\n",
		"services/b/tracing/t.go": "package tracing\n\nfunc Start(n string) {}\n",
		"services/b/main.go": `package main

import "github.com/acme/b/tracing"

func main() { tracing.Start("b") }
`,
		// A name declared in one place but mentioned in many files.
		"packages/common/go.mod":    "module github.com/acme/common\n",
		"packages/common/common.go": "package common\n\nfunc GetUser() string { return \"\" }\n",
		"services/c/go.mod":         "module github.com/acme/c\n",
		"services/c/main.go":        "package main\n\nimport \"github.com/acme/common\"\n\nfunc main() { common.GetUser() }\n",
	}
}

func defsOf(t *testing.T, s *Server, sym, qual, from string) defAnswer {
	t.Helper()
	ans, err := s.resolveDefFrom(context.Background(), sym, qual, from)
	if err != nil {
		t.Fatal(err)
	}
	return ans
}

func paths(ans defAnswer) []string {
	var out []string
	for _, d := range ans.Defs {
		out = append(out, fmt.Sprintf("%s:%d", d.Path, d.Line))
	}
	return out
}

func TestParseGoMod(t *testing.T) {
	mod, repl := parseGoMod(`// header
module "github.com/acme/x" // trailing

go 1.22

require github.com/acme/y v1.0.0

replace github.com/acme/y => ../y
replace (
	github.com/acme/z v1.2.3 => ./vendor/z // local
	github.com/acme/far => github.com/other/far v1.0.0
)
`)
	if mod != "github.com/acme/x" {
		t.Errorf("module = %q", mod)
	}
	want := [][2]string{{"github.com/acme/y", "../y"}, {"github.com/acme/z", "./vendor/z"}}
	if fmt.Sprint(repl) != fmt.Sprint(want) {
		t.Errorf("replace = %v, want %v (a replace to another module is not a directory)", repl, want)
	}
}

func TestGuessPkgName(t *testing.T) {
	for in, want := range map[string]string{
		"github.com/acme/tracing":       "tracing",
		"github.com/acme/pkg/v2":        "pkg",
		"gopkg.in/yaml.v3":              "yaml",
		"github.com/acme/go-thing":      "thing",
		"github.com/acme/thing-go":      "thing",
		"github.com/acme/some-lib":      "some_lib",
		"github.com/acme/logger/zlog":   "zlog",
		"example.com/mod/internal/util": "util",
	} {
		if got := guessPkgName(in); got != want {
			t.Errorf("guessPkgName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestGoImports(t *testing.T) {
	got := goImports([]byte(`package x

import "fmt"
import (
	a "github.com/acme/a"
	. "github.com/acme/dot"
	_ "github.com/acme/blank"
	"github.com/acme/plain"
)

func Body() { this is not valid go and must not matter
`))
	want := []goImport{
		{"", "fmt"}, {"a", "github.com/acme/a"}, {".", "github.com/acme/dot"},
		{"_", "github.com/acme/blank"}, {"", "github.com/acme/plain"},
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("imports = %v, want %v", got, want)
	}
}

func TestGoDeclHits(t *testing.T) {
	src := []byte(`package p

func Start(name string) {}
func (s *Span) Start() {}
func Generic[T any](v T) {}

const (
	// Start is documented here.
	Alpha = 1
	Beta, Start2 = 2, 3
)

type (
	Gamma struct {
		Start int
	}
	Start3 int
)

var Start4, Start5 = 1, 2

type Span struct {
	Start int
}

func use() { Start("x") }
`)
	cases := map[string][]string{
		"Start":    {"3:f", "4:m"},
		"Generic":  {"5:f"},
		"Alpha":    {"9:f"},
		"Start2":   {"10:f"},
		"Gamma":    {"14:f"},
		"Start3":   {"17:f"},
		"Start4":   {"20:f"},
		"Start5":   {"20:f"},
		"Span":     {"22:f"},
		"use":      {"26:f"},
		"nowhere":  nil,
		"StartAll": nil,
	}
	for sym, want := range cases {
		var got []string
		for _, h := range goDeclHits("p.go", src, sym) {
			k := "f"
			if h.method {
				k = "m"
			}
			got = append(got, fmt.Sprintf("%d:%s", h.Line, k))
		}
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("%s: got %v, want %v", sym, got, want)
		}
	}
}

func TestDefFromImportPicksTheImportedPackage(t *testing.T) {
	s := defRepo(t, monorepo())

	// tr.Start: the alias maps to github.com/acme/tracing, linked by replace.
	ans := defsOf(t, s, "Start", "tr", "services/a/main.go")
	if got := paths(ans); len(got) != 1 || got[0] != "packages/tracing/trace.go:3" || ans.Scope != "import" {
		t.Fatalf("tr.Start = %v scope %q", got, ans.Scope)
	}
	// tracing.Start in b imports its own tracing, not the shared one.
	ans = defsOf(t, s, "Start", "tracing", "services/b/main.go")
	if got := paths(ans); len(got) != 1 || got[0] != "services/b/tracing/t.go:3" {
		t.Fatalf("b tracing.Start = %v", got)
	}
	// A module path with its own go.mod inside the workspace.
	ans = defsOf(t, s, "Info", "zlog", "services/a/main.go")
	if got := paths(ans); len(got) != 1 || got[0] != "packages/logger/zlog/log.go:3" {
		t.Fatalf("zlog.Info = %v", got)
	}
	// A package of the clicked file's own module.
	ans = defsOf(t, s, "Helper", "util", "services/a/main.go")
	if got := paths(ans); len(got) != 1 || got[0] != "services/a/internal/util/u.go:3" {
		t.Fatalf("util.Helper = %v", got)
	}
	// pkg.Sym is never a method, even when a method has the name.
	ans = defsOf(t, s, "Start", "util", "services/a/main.go")
	if len(ans.Defs) != 0 {
		t.Fatalf("util.Start found %v; the only Start in util is a method", paths(ans))
	}
	// Grouped declarations are found in the imported package.
	for sym, line := range map[string]int{"DefaultName": 12, "Option": 17, "Hook": 18, "Enabled": 21, "Verbose": 21, "Span": 7} {
		ans = defsOf(t, s, sym, "tr", "services/a/main.go")
		if got := paths(ans); len(got) != 1 || got[0] != fmt.Sprintf("packages/tracing/trace.go:%d", line) {
			t.Errorf("tr.%s = %v, want line %d", sym, got, line)
		}
	}
}

func TestDefFromExternalPackageIsNotGuessed(t *testing.T) {
	files := monorepo()
	// A workspace function that happens to share the name of fmt.Println.
	files["services/a/other.go"] = "package main\n\nfunc Println() {}\n"
	s := defRepo(t, files)
	ans := defsOf(t, s, "Println", "fmt", "services/a/main.go")
	if len(ans.Defs) != 0 || ans.Scope != "external" || ans.Note != "fmt" {
		t.Fatalf("fmt.Println = %v scope %q note %q; want an external package and no jump", paths(ans), ans.Scope, ans.Note)
	}
}

func TestDefFromPackageNameDifferingFromDirectory(t *testing.T) {
	files := monorepo()
	files["packages/odd/go.mod"] = "module github.com/acme/odd\n"
	files["packages/odd/x.go"] = "package different\n\nfunc Thing() {}\n"
	files["services/a/odd.go"] = "package main\n\nimport \"github.com/acme/odd\"\n\nfunc f() { different.Thing() }\n"
	s := defRepo(t, files)
	ans := defsOf(t, s, "Thing", "different", "services/a/odd.go")
	if got := paths(ans); len(got) != 1 || got[0] != "packages/odd/x.go:3" {
		t.Fatalf("different.Thing = %v", got)
	}
}

func TestDefFromUnqualifiedPrefersDirThenModule(t *testing.T) {
	files := monorepo()
	files["services/a/internal/util/dup.go"] = "package util\n\nfunc run() {}\n"
	s := defRepo(t, files)
	// run is declared in services/a (same dir as main.go) and util (same
	// module); the same directory wins and is the only answer.
	ans := defsOf(t, s, "run", "", "services/a/main.go")
	if got := paths(ans); len(got) != 1 || got[0] != "services/a/run.go:3" || ans.Scope != "dir" {
		t.Fatalf("run = %v scope %q", got, ans.Scope)
	}
	// Not in the directory: the module is searched next.
	ans = defsOf(t, s, "Helper", "", "services/a/main.go")
	if got := paths(ans); len(got) != 1 || got[0] != "services/a/internal/util/u.go:3" || ans.Scope != "module" {
		t.Fatalf("Helper = %v scope %q", got, ans.Scope)
	}
	// Not in the module: the rest of the workspace.
	ans = defsOf(t, s, "GetUser", "", "services/a/main.go")
	if got := paths(ans); len(got) != 1 || got[0] != "packages/common/common.go:3" || ans.Scope != "workspace" {
		t.Fatalf("GetUser = %v scope %q", got, ans.Scope)
	}
}

func TestDefFromMethodCallListsEveryCandidateMethodsFirst(t *testing.T) {
	s := defRepo(t, monorepo())
	// x.Start() with x a variable: methods named Start, nearest first, then
	// the functions of that name. The picker shows them; nothing jumps blind.
	ans := defsOf(t, s, "Start", "x", "services/a/main.go")
	got := paths(ans)
	if len(got) < 3 {
		t.Fatalf("x.Start = %v, want every Start in the workspace", got)
	}
	if !ans.Defs[0].method || ans.Defs[0].Path != "services/a/internal/util/u.go" {
		t.Errorf("first candidate = %v, want the method nearest the clicked file", got[0])
	}
}

func TestDefFromValueQualifierIgnoresBlankImports(t *testing.T) {
	files := monorepo()
	files["services/a/x.go"] = "package main\n\ntype X struct{}\n\nfunc (x *X) Run() {}\n\nfunc getX() *X { return nil }\n"
	files["services/a/blank.go"] = "package main\n\nimport _ \"embed\"\n\nfunc f() { getX().Run() }\n"
	files["services/a/blankws.go"] = "package main\n\nimport _ \"github.com/acme/a/internal/util\"\n\nfunc g() { getX().Run() }\n"
	s := defRepo(t, files)
	// "_" is the qualifier of a name reached through a value, as in
	// getX().Run(): a blank import binds no name, so it is a method call.
	for _, from := range []string{"services/a/blank.go", "services/a/blankws.go"} {
		ans := defsOf(t, s, "Run", "_", from)
		if got := paths(ans); len(got) == 0 || got[0] != "services/a/x.go:5" || ans.Scope == "external" || ans.Scope == "import" {
			t.Errorf("%s: getX().Run = %v scope %q note %q, want the method in services/a/x.go", from, got, ans.Scope, ans.Note)
		}
	}
}

func TestDefFromDotImport(t *testing.T) {
	files := monorepo()
	files["services/c/dot.go"] = "package main\n\nimport . \"github.com/acme/common\"\n\nfunc f() { GetUser() }\n"
	s := defRepo(t, files)
	ans := defsOf(t, s, "GetUser", "", "services/c/dot.go")
	if got := paths(ans); len(got) != 1 || got[0] != "packages/common/common.go:3" {
		t.Fatalf("dot-imported GetUser = %v", got)
	}
}

// A name mentioned in far more files than the plain search scans must still
// be found: the scan counts declaring files, not mentions.
func TestDefFromVeryCommonName(t *testing.T) {
	files := monorepo()
	for i := 0; i < 700; i++ {
		files[fmt.Sprintf("services/many/f%03d.go", i)] = fmt.Sprintf("package many\n\nfunc F%d() { GetUser() }\n", i)
	}
	// Sorted last, so a scan that stops at 400 mentions never reaches it.
	files["zzz/z.go"] = "package zzz\n\nfunc GetUser() {}\n"
	files["services/many/go.mod"] = "module github.com/acme/many\n"
	s := defRepo(t, files)
	ans := defsOf(t, s, "GetUser", "", "services/many/f000.go")
	got := paths(ans)
	if len(got) != 2 {
		t.Fatalf("GetUser = %v, want both declarations", got)
	}
	// The same module's declaration is nearer than the others.
	ans = defsOf(t, s, "GetUser", "common", "services/c/main.go")
	if got := paths(ans); len(got) != 1 || got[0] != "packages/common/common.go:3" {
		t.Fatalf("common.GetUser = %v", got)
	}
}

func TestDefFromNonGoFileFallsBackToTheIndex(t *testing.T) {
	s := defRepo(t, map[string]string{
		"a/one.py": "def handler(req):\n    return helper(req)\n",
		"a/two.py": "def helper(x):\n    return x\n",
		"b/two.py": "def helper(x):\n    return 2\n",
	})
	ans := defsOf(t, s, "helper", "", "a/one.py")
	if got := paths(ans); len(got) != 1 || got[0] != "a/two.py:1" {
		t.Fatalf("helper = %v, want the same directory first and alone", got)
	}
	ans = defsOf(t, s, "handler", "", "b/two.py")
	if got := paths(ans); len(got) != 1 || got[0] != "a/one.py:1" {
		t.Fatalf("handler = %v", got)
	}
}

func TestDefEndpointFromParameters(t *testing.T) {
	s := defRepo(t, monorepo())
	q := url.Values{"sym": {"Start"}, "qual": {"tr"}, "from": {"services/a/main.go"}}
	code, body := get(t, s, "/api/def?"+q.Encode())
	if code != 200 {
		t.Fatalf("status %d: %v", code, body)
	}
	defs, _ := body["defs"].([]any)
	if len(defs) != 1 || body["scope"] != "import" {
		t.Fatalf("body = %v", body)
	}
	d := defs[0].(map[string]any)
	if d["path"] != "packages/tracing/trace.go" || d["line"] != float64(3) || !strings.Contains(d["pre"].(string)+d["mid"].(string)+d["post"].(string), "Start") {
		t.Errorf("def = %v", d)
	}
	// The plain request, as the web UI sends it, keeps working unchanged.
	code, body = get(t, s, "/api/def?sym=Start&path=services/a/main.go")
	if code != 200 || body["lsp"] == nil {
		t.Errorf("plain /api/def = %d %v", code, body)
	}
	for _, bad := range []string{
		"sym=Start&from=../../etc/passwd",
		"sym=Start&from=services/a/main.go&qual=a.b",
		"sym=not+ident&from=services/a/main.go",
	} {
		if code, _ := get(t, s, "/api/def?"+bad); code != 400 {
			t.Errorf("%s: status %d, want 400", bad, code)
		}
	}
}

func TestModuleTableIsCachedUntilTheIndexChanges(t *testing.T) {
	s := defRepo(t, monorepo())
	a := s.defs.modules(s.ix)
	if b := s.defs.modules(s.ix); a != b {
		t.Error("the module table was rebuilt with no change")
	}
	s.ix.Build()
	if b := s.defs.modules(s.ix); a == b {
		t.Error("the module table was not rebuilt after the index was")
	}
}

// The terminal UI's own engine answers the navigation client's Definition
// call: imports decide, an outside package is reported, no language server
// is started.
func TestTUIDefinitionOverHTTP(t *testing.T) {
	root := t.TempDir()
	for rel, body := range monorepo() {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	base, stop, err := startTUIEngine(root)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	c := engine.NewHTTP(base, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	for { // wait for the index
		r, err := c.Find(ctx, "trace", 5)
		if err != nil {
			t.Fatal(err)
		}
		if len(r.Results) > 0 && !r.Indexing {
			break
		}
		if ctx.Err() != nil {
			t.Fatal("index never became ready")
		}
		time.Sleep(20 * time.Millisecond)
	}
	got, err := c.Definition(ctx, engine.DefQuery{Path: "services/a/main.go", Word: "Start", Qual: "tr"})
	if err != nil || len(got.Defs) != 1 || got.Defs[0].Path != "packages/tracing/trace.go" || got.Defs[0].Line != 3 ||
		!strings.Contains(got.Defs[0].Text, "func Start(name string)") {
		t.Fatalf("tr.Start = %+v, %v", got, err)
	}
	got, err = c.Definition(ctx, engine.DefQuery{Path: "services/a/main.go", Word: "Println", Qual: "fmt"})
	if err != nil || len(got.Defs) != 0 || got.External != "fmt" {
		t.Fatalf("fmt.Println = %+v, %v", got, err)
	}
	if _, err := c.Definition(ctx, engine.DefQuery{Path: "../escape.go", Word: "X"}); err == nil {
		t.Error("a path outside the workspace was accepted")
	}
}
