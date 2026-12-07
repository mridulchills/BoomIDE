package codeview

import (
	"unicode"

	"github.com/charmbracelet/x/ansi"
)

// Token is an identifier found in a line of code: the word a reviewer can ask
// the definition of.
type Token struct {
	Word string
	// Qual is the name written before a dot, the `pkg` of `pkg.Word`. It is
	// "_" when the dot follows something that cannot be a package (a call,
	// an index or a field, as in `f().Word` or `s.field.Word`), so the lookup
	// still knows Word is reached through a value. It is "" for a bare name.
	Qual string
	// Start and End are display columns of the word in the line, End
	// exclusive, with tabs expanded at TabWidth.
	Start, End int
}

// glyph is one character of a line with where it sits on screen.
type glyph struct {
	r     rune
	col   int // display column of its first cell
	width int // cells it takes
	byteI int // byte offset in the text
}

// layoutLine lays the characters of text out the way Render draws them: tabs
// to the next tab stop, control characters not at all.
func layoutLine(text string) []glyph {
	gs := make([]glyph, 0, len(text))
	col := 0
	for i, r := range text {
		w := 1
		switch {
		case r == '\t':
			w = TabWidth - col%TabWidth
		case r < 0x20 || r == 0x7f:
			continue
		default:
			if cw := ansi.StringWidth(string(r)); cw != 1 {
				w = cw
			}
		}
		gs = append(gs, glyph{r, col, w, i})
		col += w
	}
	return gs
}

func isIdentRune(r rune) bool {
	return r == '_' || r == '$' || unicode.IsLetter(r) || unicode.IsDigit(r)
}

// keywords are words that never have a definition to open, across the
// languages the viewer shows. A name that is also a keyword somewhere (such as
// `type`) is left out when it is a common identifier elsewhere.
var keywords = map[string]bool{
	// Go
	"break": true, "case": true, "chan": true, "const": true, "continue": true, "default": true,
	"defer": true, "else": true, "fallthrough": true, "for": true, "func": true, "go": true,
	"goto": true, "if": true, "import": true, "interface": true, "map": true, "package": true,
	"range": true, "return": true, "select": true, "struct": true, "switch": true, "type": true,
	"var": true,
	// predeclared
	"nil": true, "true": true, "false": true, "iota": true, "string": true, "int": true,
	"int8": true, "int16": true, "int32": true, "int64": true, "uint": true, "uint8": true,
	"uint16": true, "uint32": true, "uint64": true, "uintptr": true, "float32": true,
	"float64": true, "bool": true, "byte": true, "rune": true, "error": true, "any": true,
	"append": true, "cap": true, "clear": true, "close": true, "complex": true, "copy": true,
	"delete": true, "imag": true, "len": true, "make": true, "max": true, "min": true,
	"new": true, "panic": true, "print": true, "println": true, "real": true, "recover": true,
	// common to many languages
	"abstract": true, "async": true, "await": true, "catch": true, "class": true, "def": true,
	"del": true, "elif": true, "enum": true, "except": true, "export": true, "extends": true,
	"finally": true, "function": true, "impl": true, "implements": true,
	"in": true, "is": true, "lambda": true, "let": true, "mut": true, "None": true,
	"not": true, "null": true, "pass": true, "pub": true, "raise": true, "self": true,
	"this": true, "throw": true, "try": true, "undefined": true,
	"while": true, "yield": true, "and": true, "or": true, "as": true, "True": true,
	"False": true, "void": true, "typeof": true,
}

// IsKeyword reports whether w is a language keyword or a predeclared name.
func IsKeyword(w string) bool { return keywords[w] }

// inLiteral reports whether gs[i] sits inside a string, a character literal or
// a comment of a C-like or hash-comment line. It is a heuristic on one line,
// enough to keep a click inside a literal or a comment from looking for a
// definition.
func inLiteral(gs []glyph, i int) bool {
	var quote rune
	for j := 0; j < i; j++ {
		r := gs[j].r
		switch {
		case quote != 0:
			if r == '\\' && quote != '`' {
				j++ // skip the escaped character
			} else if r == quote {
				quote = 0
			}
		case r == '"' || r == '\'' || r == '`':
			quote = r
		case r == '/' && j+1 < len(gs) && (gs[j+1].r == '/' || gs[j+1].r == '*'):
			return true
		case r == '#' && j == firstNonSpace(gs):
			return true
		}
	}
	return quote != 0
}

func firstNonSpace(gs []glyph) int {
	for i, g := range gs {
		if g.r != ' ' && g.r != '\t' {
			return i
		}
	}
	return len(gs)
}

// TokenAt returns the identifier shown at display column col of text. ok is
// false on whitespace, punctuation, numbers, keywords, and inside strings and
// comments.
func TokenAt(text string, col int) (Token, bool) {
	gs := layoutLine(text)
	at := -1
	for i, g := range gs {
		if col >= g.col && col < g.col+g.width {
			at = i
			break
		}
	}
	if at < 0 || !isIdentRune(gs[at].r) {
		return Token{}, false
	}
	return tokenAround(text, gs, at)
}

// tokenAround builds the token whose identifier contains gs[at].
func tokenAround(text string, gs []glyph, at int) (Token, bool) {
	lo, hi := at, at
	for lo > 0 && isIdentRune(gs[lo-1].r) {
		lo--
	}
	for hi+1 < len(gs) && isIdentRune(gs[hi+1].r) {
		hi++
	}
	end := len(text)
	if hi+1 < len(gs) {
		end = gs[hi+1].byteI
	}
	word := text[gs[lo].byteI:end]
	if unicode.IsDigit(gs[lo].r) || keywords[word] || inLiteral(gs, lo) {
		return Token{}, false
	}
	t := Token{Word: word, Start: gs[lo].col, End: gs[hi].col + gs[hi].width}
	if lo > 0 && gs[lo-1].r == '.' {
		q := lo - 1 // the dot
		j := q
		for j > 0 && isIdentRune(gs[j-1].r) {
			j--
		}
		switch {
		case j < q && j > 0 && gs[j-1].r == '.':
			t.Qual = "_"
		case j < q && !unicode.IsDigit(gs[j].r):
			t.Qual = text[gs[j].byteI:gs[q].byteI]
		case j == q && q > 0 && (gs[q-1].r == ')' || gs[q-1].r == ']'):
			t.Qual = "_"
		}
	}
	return t, true
}

// Primary returns the identifier a keyboard shortcut should open for a whole
// line: the first call (a name followed by an opening parenthesis), else the
// first capitalised name, else the first name. ok is false when the line has
// none.
func Primary(text string) (Token, bool) {
	gs := layoutLine(text)
	var firstCap, first *Token
	for i := 0; i < len(gs); {
		if !isIdentRune(gs[i].r) {
			i++
			continue
		}
		t, ok := tokenAround(text, gs, i)
		j := i
		for j < len(gs) && isIdentRune(gs[j].r) {
			j++
		}
		if ok {
			if j < len(gs) && gs[j].r == '(' {
				return t, true
			}
			if first == nil {
				c := t
				first = &c
			}
			if firstCap == nil && unicode.IsUpper([]rune(t.Word)[0]) {
				c := t
				firstCap = &c
			}
		}
		i = j
	}
	switch {
	case firstCap != nil:
		return *firstCap, true
	case first != nil:
		return *first, true
	}
	return Token{}, false
}
