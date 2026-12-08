package main

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"px0/internal/tui/engine"
)

// memberRepo is the shape of the case that was reported: a function takes a
// struct of another package of its module as a parameter and reads a field.
func memberRepo() map[string]string {
	return map[string]string{
		"services/main/go.mod": "module github.com/acme/main\n\ngo 1.22\n",
		"services/main/models/txn.go": `package models

type AwardPiesInput struct {
	UserID     string
	EarnReason string
	Amount     int
}

type Base struct {
	ID int
}

func (b *Base) Touch() {}

type Ledger struct {
	Base
	Name string
}

func (l *Ledger) Close() {}

func (l Ledger) Open() {}

type Account struct {
	*Base
	Balance int
}

type (
	Grouped struct {
		Reason string
	}
	Sibling struct {
		Reason string
	}
)

type Runner interface {
	Run() error
}

type Alias = AwardPiesInput

type Defined AwardPiesInput

func (d Defined) Only() {}
`,
		// Decoys: other types with the same member names.
		"services/main/models/refund.go": `package models

type Refund struct {
	EarnReason string
	Count      int
}

func (r *Refund) Close() {}
`,
		"services/main/internal/domain/pieReward/awardPies.go": `package pieReward

import (
	"net/http"

	"github.com/acme/main/models"
)

func AwardPies(awardPiesInput models.AwardPiesInput) string {
	reason := awardPiesInput.EarnReason
	return reason
}

func Serve(r *http.Request) string {
	return r.Header.Get("x")
}
`,
		"services/main/internal/domain/pieReward/svc.go": `package pieReward

type Svc struct{ Count int }

type Other struct{ Count int }

func (s *Svc) Run() int {
	s.Helper()
	return s.Count
}

func (s *Svc) Helper() {}

func (o *Other) Helper() {}

func byValue(s Svc, p *Svc) int {
	p.Helper()
	return s.Count
}
`,
		"services/main/internal/domain/pieReward/vars.go": `package pieReward

import "github.com/acme/main/models"

func usage(x any, items []models.AwardPiesInput, byName map[string]*models.AwardPiesInput) {
	composite := models.Ledger{}
	_ = composite.Name
	pointer := &models.AwardPiesInput{}
	_ = pointer.EarnReason
	fresh := new(models.AwardPiesInput)
	_ = fresh.EarnReason
	var declared models.AwardPiesInput
	_ = declared.EarnReason
	var withValue = &models.AwardPiesInput{}
	_ = withValue.EarnReason
	made := make([]models.AwardPiesInput, 3)
	_ = made[0].EarnReason
	for _, it := range items {
		_ = it.EarnReason
	}
	for _, lit := range []models.AwardPiesInput{{}} {
		_ = lit.EarnReason
	}
	for key, val := range byName {
		_, _ = key, val.EarnReason
	}
	asserted, ok := x.(models.AwardPiesInput)
	_, _ = asserted.EarnReason, ok
	switch sw := x.(type) {
	case models.AwardPiesInput:
		_ = sw.EarnReason
	case int:
		_ = sw
	}
	closure := func(c models.AwardPiesInput) string { return c.EarnReason }
	_ = closure
}

func embedded() {
	var l models.Ledger
	_ = l.ID
	l.Touch()
	l.Close()
	l.Open()
	_ = l.Base
	var a models.Account
	_ = a.ID
	var g models.Grouped
	_ = g.Reason
	var r models.Runner
	_ = r.Run()
	var al models.Alias
	_ = al.EarnReason
	var df models.Defined
	_ = df.EarnReason
	df.Only()
}
`,
		"services/main/internal/dom/wrap.go": `package dom

import "github.com/acme/main/models"

type Wrapper struct {
	models.Base
	Extra int
}

func use(w Wrapper) int { return w.ID + w.Extra }

func local(w Wrapper) {
	wl := Wrapper{}
	_ = wl.Extra
}
`,
		"services/main/internal/dom/uninferable.go": `package dom

func someFunc() *struct{} { return nil }

func use2() {
	x := someFunc()
	_ = x.EarnReason
	x.Count = 2
	EarnReason := 3
	_ = EarnReason
}
`,
		// A second module with the same field names, further away.
		"services/billing/go.mod": "module github.com/acme/billing\n",
		"services/billing/inv.go": `package billing

type Invoice struct {
	EarnReason string
}

func (i Invoice) Close() {}
`,
		// Shadowing: a variable named like an imported package.
		"services/main/internal/dom/shadow.go": `package dom

import "github.com/acme/main/models"

type Local struct{ Name string }

func shadow(models Local) string { return models.Name }

func notShadowed() models.Base { return models.Base{} }
`,
		// Two functions with a parameter of the same name and different types.
		"services/main/internal/dom/scopes.go": `package dom

type A struct{ Value int }

type B struct{ Value string }

func first(in A) int { return in.Value }

func second(in B) string { return in.Value }
`,
		// Dot import.
		"services/main/internal/dom/dot.go": `package dom

import . "github.com/acme/main/models"

func dotted(r Refund) int { return r.Count }
`,
	}
}

// lineOf is the 1-based line of the n-th (1-based) line of src containing marker.
func lineOf(t *testing.T, files map[string]string, file, marker string, n int) int {
	t.Helper()
	for i, l := range strings.Split(files[file], "\n") {
		if strings.Contains(l, marker) {
			if n--; n == 0 {
				return i + 1
			}
		}
	}
	t.Fatalf("%s: no occurrence %d of %q", file, n, marker)
	return 0
}

func defsAt(t *testing.T, s *Server, sym, qual, from string, line int) defAnswer {
	t.Helper()
	ans, err := s.resolveDefAt(t.Context(), sym, qual, from, line)
	if err != nil {
		t.Fatal(err)
	}
	return ans
}

func wantOnly(t *testing.T, label string, ans defAnswer, want ...string) {
	t.Helper()
	got := paths(ans)
	sort.Strings(got)
	sort.Strings(want)
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("%s = %v (scope %q note %q), want %v", label, got, ans.Scope, ans.Note, want)
	}
}

// The reported case: `awardPiesInput.EarnReason`, with awardPiesInput a
// parameter of an imported struct type.
func TestDefFromFieldOfParameterOfImportedStruct(t *testing.T) {
	files := memberRepo()
	s := defRepo(t, files)
	from := "services/main/internal/domain/pieReward/awardPies.go"
	line := lineOf(t, files, from, "awardPiesInput.EarnReason", 1)
	want := fmt.Sprintf("services/main/models/txn.go:%d", lineOf(t, files, "services/main/models/txn.go", "EarnReason string", 1))

	ans := defsAt(t, s, "EarnReason", "awardPiesInput", from, line)
	wantOnly(t, "awardPiesInput.EarnReason", ans, want) // not Refund.EarnReason, not Invoice.EarnReason
	if ans.Scope != "type" {
		t.Errorf("scope = %q, want type", ans.Scope)
	}
	// Without a line the one declaration of the name still decides.
	wantOnly(t, "awardPiesInput.EarnReason (no line)", defsAt(t, s, "EarnReason", "awardPiesInput", from, 0), want)
	// resolveDefFrom, the entry point without a line, behaves the same.
	wantOnly(t, "resolveDefFrom", defsOf(t, s, "EarnReason", "awardPiesInput", from), want)
}

func TestDefFromMethodOnReceiver(t *testing.T) {
	files := memberRepo()
	s := defRepo(t, files)
	from := "services/main/internal/domain/pieReward/svc.go"
	helper := fmt.Sprintf("%s:%d", from, lineOf(t, files, from, "func (s *Svc) Helper", 1))
	count := fmt.Sprintf("%s:%d", from, lineOf(t, files, from, "type Svc struct", 1))

	// The pointer receiver s: Svc.Helper, not Other.Helper.
	wantOnly(t, "s.Helper (pointer receiver)", defsAt(t, s, "Helper", "s", from, lineOf(t, files, from, "s.Helper()", 1)), helper)
	wantOnly(t, "s.Count", defsAt(t, s, "Count", "s", from, lineOf(t, files, from, "return s.Count", 1)), count)
	// A value parameter and a pointer parameter of the same type.
	wantOnly(t, "p.Helper (pointer param)", defsAt(t, s, "Helper", "p", from, lineOf(t, files, from, "p.Helper()", 1)), helper)
	wantOnly(t, "s.Count (value param)", defsAt(t, s, "Count", "s", from, lineOf(t, files, from, "return s.Count", 2)), count)
}

func TestDefFromVariablesWhoseTypeIsWritten(t *testing.T) {
	files := memberRepo()
	s := defRepo(t, files)
	from := "services/main/internal/domain/pieReward/vars.go"
	field := fmt.Sprintf("services/main/models/txn.go:%d", lineOf(t, files, "services/main/models/txn.go", "EarnReason string", 1))
	name := fmt.Sprintf("services/main/models/txn.go:%d", lineOf(t, files, "services/main/models/txn.go", "Name string", 1))

	for _, c := range []struct{ use, qual, sym, want string }{
		{"composite.Name", "composite", "Name", name},
		{"pointer.EarnReason", "pointer", "EarnReason", field},
		{"fresh.EarnReason", "fresh", "EarnReason", field},
		{"declared.EarnReason", "declared", "EarnReason", field},
		{"withValue.EarnReason", "withValue", "EarnReason", field},
		{"it.EarnReason", "it", "EarnReason", field},
		{"lit.EarnReason", "lit", "EarnReason", field},
		{"val.EarnReason", "val", "EarnReason", field},
		{"asserted.EarnReason", "asserted", "EarnReason", field},
		{"sw.EarnReason", "sw", "EarnReason", field},
		{"c.EarnReason", "c", "EarnReason", field},
	} {
		ans := defsAt(t, s, c.sym, c.qual, from, lineOf(t, files, from, c.use, 1))
		wantOnly(t, c.use, ans, c.want)
		if ans.Scope != "type" {
			t.Errorf("%s: scope = %q, want type", c.use, ans.Scope)
		}
	}
}

func TestDefFromEmbeddedAndAliasedTypes(t *testing.T) {
	files := memberRepo()
	s := defRepo(t, files)
	from := "services/main/internal/domain/pieReward/vars.go"
	txn := "services/main/models/txn.go"
	at := func(marker string) string {
		return fmt.Sprintf("%s:%d", txn, lineOf(t, files, txn, marker, 1))
	}
	line := func(use string) int { return lineOf(t, files, from, use, 1) }

	// A field promoted through an embedded struct (one level), and through an
	// embedded pointer.
	wantOnly(t, "l.ID", defsAt(t, s, "ID", "l", from, line("l.ID")), at("ID int"))
	wantOnly(t, "a.ID", defsAt(t, s, "ID", "a", from, line("a.ID")), at("ID int"))
	// A method promoted through embedding.
	wantOnly(t, "l.Touch", defsAt(t, s, "Touch", "l", from, line("l.Touch()")), at("func (b *Base) Touch"))
	// Methods of the type itself, pointer and value receivers.
	wantOnly(t, "l.Close", defsAt(t, s, "Close", "l", from, line("l.Close()")), at("func (l *Ledger) Close")) // not Refund.Close
	wantOnly(t, "l.Open", defsAt(t, s, "Open", "l", from, line("l.Open()")), at("func (l Ledger) Open"))
	// The embedded field itself is declared where the embedding is written.
	wantOnly(t, "l.Base", defsAt(t, s, "Base", "l", from, line("l.Base")), at("\tBase"))
	// A struct in a grouped type block: its own field, not its sibling's.
	wantOnly(t, "g.Reason", defsAt(t, s, "Reason", "g", from, line("g.Reason")), at("\t\tReason string"))
	// An interface method.
	wantOnly(t, "r.Run", defsAt(t, s, "Run", "r", from, line("r.Run()")), at("Run() error"))
	// type A = B keeps B's fields and methods; type D B keeps the fields only.
	wantOnly(t, "al.EarnReason", defsAt(t, s, "EarnReason", "al", from, line("_ = al.EarnReason")), at("EarnReason string"))
	wantOnly(t, "df.EarnReason", defsAt(t, s, "EarnReason", "df", from, line("_ = df.EarnReason")), at("EarnReason string"))
	wantOnly(t, "df.Only", defsAt(t, s, "Only", "df", from, line("df.Only()")), at("func (d Defined) Only"))

	// An embedded type of another package, reached from this package.
	wrap := "services/main/internal/dom/wrap.go"
	wantOnly(t, "w.ID", defsAt(t, s, "ID", "w", wrap, lineOf(t, files, wrap, "w.ID", 1)), at("ID int"))
	wantOnly(t, "w.Extra", defsAt(t, s, "Extra", "wl", wrap, lineOf(t, files, wrap, "wl.Extra", 1)),
		fmt.Sprintf("%s:%d", wrap, lineOf(t, files, wrap, "Extra int", 1)))
}

func TestDefFromExternalTypeIsNotGuessed(t *testing.T) {
	files := memberRepo()
	s := defRepo(t, files)
	from := "services/main/internal/domain/pieReward/awardPies.go"
	ans := defsAt(t, s, "Header", "r", from, lineOf(t, files, from, "r.Header", 1))
	if len(ans.Defs) != 0 || ans.Scope != "external" || ans.Note != "net/http" {
		t.Fatalf("r.Header = %v scope %q note %q, want net/http reported and no jump", paths(ans), ans.Scope, ans.Note)
	}
}

func TestDefFromVariableTheTypeOfWhichCannotBeReadListsEveryMember(t *testing.T) {
	files := memberRepo()
	s := defRepo(t, files)
	from := "services/main/internal/dom/uninferable.go"
	ans := defsAt(t, s, "EarnReason", "x", from, lineOf(t, files, from, "x.EarnReason", 1))
	// Every struct field of that name, and nothing that only mentions the name
	// (the local variable and the assignments in uninferable.go).
	wantOnly(t, "x.EarnReason", ans,
		fmt.Sprintf("services/main/models/txn.go:%d", lineOf(t, files, "services/main/models/txn.go", "EarnReason string", 1)),
		fmt.Sprintf("services/main/models/refund.go:%d", lineOf(t, files, "services/main/models/refund.go", "EarnReason string", 1)),
		fmt.Sprintf("services/billing/inv.go:%d", lineOf(t, files, "services/billing/inv.go", "EarnReason string", 1)))
	// Ranked like the other fallbacks: the same module before another module.
	if got := ans.Defs[len(ans.Defs)-1].Path; got != "services/billing/inv.go" {
		t.Errorf("last candidate = %s, want the other module's", got)
	}
	// Methods and fields both count.
	ans = defsAt(t, s, "Close", "x", from, lineOf(t, files, from, "x.EarnReason", 1))
	if got := paths(ans); len(got) != 3 {
		t.Errorf("x.Close = %v, want the three Close methods", got)
	}
	// A value reached through a call or an index has no variable to read.
	wantOnly(t, "f().EarnReason", defsAt(t, s, "EarnReason", "_", from, 0),
		fmt.Sprintf("services/main/models/txn.go:%d", lineOf(t, files, "services/main/models/txn.go", "EarnReason string", 1)),
		fmt.Sprintf("services/main/models/refund.go:%d", lineOf(t, files, "services/main/models/refund.go", "EarnReason string", 1)),
		fmt.Sprintf("services/billing/inv.go:%d", lineOf(t, files, "services/billing/inv.go", "EarnReason string", 1)))
}

func TestDefFromFieldsInGroupedTypeBlocksAreDeclarations(t *testing.T) {
	files := memberRepo()
	s := defRepo(t, files)
	from := "services/main/internal/dom/uninferable.go"
	// Both structs of the grouped block declare Reason; nothing infers x here.
	ans := defsAt(t, s, "Reason", "x", from, lineOf(t, files, from, "x.EarnReason", 1))
	txn := "services/main/models/txn.go"
	wantOnly(t, "x.Reason", ans,
		fmt.Sprintf("%s:%d", txn, lineOf(t, files, txn, "\t\tReason string", 1)),
		fmt.Sprintf("%s:%d", txn, lineOf(t, files, txn, "\t\tReason string", 2)))
	// The grouped type names themselves are still found as bare names.
	wantOnly(t, "Sibling", defsAt(t, s, "Sibling", "", "services/main/internal/dom/wrap.go", 0),
		fmt.Sprintf("%s:%d", txn, lineOf(t, files, txn, "Sibling struct", 1)))
}

func TestDefFromPicksTheDeclarationInScopeAtTheLine(t *testing.T) {
	files := memberRepo()
	s := defRepo(t, files)
	from := "services/main/internal/dom/scopes.go"
	a := fmt.Sprintf("%s:%d", from, lineOf(t, files, from, "type A", 1))
	b := fmt.Sprintf("%s:%d", from, lineOf(t, files, from, "type B", 1))
	wantOnly(t, "first: in.Value", defsAt(t, s, "Value", "in", from, lineOf(t, files, from, "func first", 1)), a)
	wantOnly(t, "second: in.Value", defsAt(t, s, "Value", "in", from, lineOf(t, files, from, "func second", 1)), b)
	// No line, or a line that no longer matches the file: every candidate type.
	wantOnly(t, "in.Value (no line)", defsAt(t, s, "Value", "in", from, 0), a, b)
	wantOnly(t, "in.Value (stale line)", defsAt(t, s, "Value", "in", from, 9999), a, b)
}

func TestDefFromVariableShadowingAnImport(t *testing.T) {
	files := memberRepo()
	s := defRepo(t, files)
	from := "services/main/internal/dom/shadow.go"
	local := fmt.Sprintf("%s:%d", from, lineOf(t, files, from, "type Local", 1))
	// The parameter named like the package wins at its own line ...
	wantOnly(t, "models.Name (parameter)", defsAt(t, s, "Name", "models", from, lineOf(t, files, from, "func shadow", 1)), local)
	// ... and the package still answers where no variable shadows it.
	ans := defsAt(t, s, "Base", "models", from, lineOf(t, files, from, "func notShadowed", 1))
	wantOnly(t, "models.Base (package)", ans, fmt.Sprintf("services/main/models/txn.go:%d", lineOf(t, files, "services/main/models/txn.go", "type Base", 1)))
	if ans.Scope != "import" {
		t.Errorf("scope = %q, want import", ans.Scope)
	}
}

func TestDefFromTypeFromADotImport(t *testing.T) {
	files := memberRepo()
	s := defRepo(t, files)
	from := "services/main/internal/dom/dot.go"
	wantOnly(t, "r.Count", defsAt(t, s, "Count", "r", from, lineOf(t, files, from, "r.Count", 1)),
		fmt.Sprintf("services/main/models/refund.go:%d", lineOf(t, files, "services/main/models/refund.go", "Count ", 1)))
}

// A type that is known but lacks the member (here from a stale index of the
// type) falls back to every candidate instead of answering nothing.
func TestDefFromKnownTypeWithoutTheMemberFallsBack(t *testing.T) {
	files := memberRepo()
	s := defRepo(t, files)
	from := "services/main/internal/dom/scopes.go"
	ans := defsAt(t, s, "Count", "in", from, lineOf(t, files, from, "func first", 1))
	if len(ans.Defs) == 0 {
		t.Fatal("A has no Count: want the Count fields of the workspace as candidates, got none")
	}
	if ans.Scope == "type" {
		t.Errorf("scope = %q for a fallback answer", ans.Scope)
	}
}

func TestMemberCacheIsBoundedAndFollowsTheFile(t *testing.T) {
	var c summaryLRU
	now := time.Now()
	for i := 0; i < 10; i++ {
		c.put(fmt.Sprintf("f%d.go", i), &goFileSummary{size: 1, mtime: now}, 3)
	}
	if n := c.len(); n != 3 {
		t.Fatalf("cache holds %d summaries, want its limit of 3", n)
	}
	if c.get("f0.go", 1, now) != nil {
		t.Error("the oldest summary was kept")
	}
	if c.get("f9.go", 1, now) == nil {
		t.Error("the newest summary was dropped")
	}
	if c.get("f9.go", 2, now) != nil {
		t.Error("a summary for a changed file was served")
	}
	if c.get("f9.go", 1, now) != nil {
		t.Error("a summary for a changed file was kept")
	}

	// End to end: a changed file is read again; an unchanged one is not.
	files := memberRepo()
	s := defRepo(t, files)
	from := "services/main/internal/domain/pieReward/awardPies.go"
	line := lineOf(t, files, from, "awardPiesInput.EarnReason", 1)
	defsAt(t, s, "EarnReason", "awardPiesInput", from, line)
	if s.defs.sums.len() == 0 {
		t.Fatal("no summary was kept")
	}
	txn := filepath.Join(s.ix.Root(), "services/main/models/txn.go")
	body, _ := os.ReadFile(txn)
	// Move the field down a line; the size changes, so the summary is stale.
	edited := strings.Replace(string(body), "type AwardPiesInput struct {\n", "type AwardPiesInput struct {\n\t// reason is why pies were earned\n", 1)
	if err := os.WriteFile(txn, []byte(edited), 0o644); err != nil {
		t.Fatal(err)
	}
	ans := defsAt(t, s, "EarnReason", "awardPiesInput", from, line)
	want := fmt.Sprintf("services/main/models/txn.go:%d", lineOf(t, files, "services/main/models/txn.go", "EarnReason string", 1)+1)
	wantOnly(t, "after the edit", ans, want)
}

func TestSummarizeGoToleratesBrokenSource(t *testing.T) {
	sum := summarizeGo([]byte("package p\n\ntype T struct {\n\tA int\n}\n\nfunc (t *T) M() {\n\tthis is not go\n"))
	if sum == nil || sum.types["T"] == nil || sum.methods["T"]["M"].Line != 7 {
		t.Fatalf("summary = %+v", sum)
	}
	if got := sum.types["T"].members["A"]; got.Line != 4 || got.Text != "\tA int" || got.Col != 1 {
		t.Errorf("member A = %+v", got)
	}
	if summarizeGo([]byte("not go at all")) != nil {
		t.Error("a file with no package clause has no summary")
	}
}

func TestDefEndpointTakesTheLine(t *testing.T) {
	files := memberRepo()
	s := defRepo(t, files)
	from := "services/main/internal/domain/pieReward/awardPies.go"
	q := url.Values{
		"sym": {"EarnReason"}, "qual": {"awardPiesInput"}, "from": {from},
		"line": {fmt.Sprint(lineOf(t, files, from, "awardPiesInput.EarnReason", 1))},
	}
	code, body := get(t, s, "/api/def?"+q.Encode())
	defs, _ := body["defs"].([]any)
	if code != 200 || len(defs) != 1 || body["scope"] != "type" {
		t.Fatalf("status %d body %v", code, body)
	}
	if d := defs[0].(map[string]any); d["path"] != "services/main/models/txn.go" {
		t.Errorf("def = %v", d)
	}
	// A line that is not a number is ignored, not an error.
	q.Set("line", "abc")
	if code, body := get(t, s, "/api/def?"+q.Encode()); code != 200 || len(body["defs"].([]any)) != 1 {
		t.Errorf("bad line: status %d body %v", code, body)
	}
}

// The terminal UI's engine answers a field lookup with the line it sends.
func TestTUIDefinitionOfAFieldOverHTTP(t *testing.T) {
	files := memberRepo()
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
	base, stop, err := startTUIEngine(root)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	c := engine.NewHTTP(base, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	for { // wait for the index
		r, err := c.Find(ctx, "txn", 5)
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
	from := "services/main/internal/domain/pieReward/awardPies.go"
	got, err := c.Definition(ctx, engine.DefQuery{
		Path: from, Word: "EarnReason", Qual: "awardPiesInput",
		Line: lineOf(t, files, from, "awardPiesInput.EarnReason", 1),
	})
	if err != nil || len(got.Defs) != 1 || got.Defs[0].Path != "services/main/models/txn.go" ||
		!strings.Contains(got.Defs[0].Text, "EarnReason string") {
		t.Fatalf("awardPiesInput.EarnReason = %+v, %v", got, err)
	}
}
