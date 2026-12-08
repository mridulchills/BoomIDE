package engine

import (
	"context"
	"fmt"
)

// This file is the navigation side of the engine boundary: finding files by
// name, searching the workspace, and reading any file. It is its own small
// interface, apart from Client, so code navigation can grow without touching
// what the change list and diff views depend on.

// FindResult is one file the fuzzy finder matched.
type FindResult struct {
	Path string
	Name string // basename
	Pos  []int  // byte offsets in Path of the characters that matched
}

// FindResponse is the answer to a fuzzy file search.
type FindResponse struct {
	Results  []FindResult
	Indexing bool // true while the engine is still scanning, so results may be partial
}

// SearchOpts describes a workspace text search.
type SearchOpts struct {
	Query string
	Regex bool // treat Query as a regular expression
	Case  bool // case-sensitive
	Word  bool // whole words only
	Glob  string
}

// Hit is one matching line, already split around the match.
type Hit struct {
	Line int // 1-based
	Pre  string
	Mid  string
	Post string
}

// Text is the whole snippet with the match in place.
func (h Hit) Text() string { return h.Pre + h.Mid + h.Post }

// FileHits is every hit in one file.
type FileHits struct {
	Path string
	Hits []Hit
}

// SearchResponse is the answer to a workspace search, grouped by file.
type SearchResponse struct {
	Files     []FileHits
	Total     int  // matches across all files
	Truncated bool // the engine stopped early at its result cap
}

// InvalidQueryError reports a search the engine rejected, such as a regular
// expression that does not compile. Msg is the engine's explanation.
type InvalidQueryError struct{ Msg string }

func (e *InvalidQueryError) Error() string { return "invalid query: " + e.Msg }

// FileChunk is a window of one file's lines.
type FileChunk struct {
	Path  string
	Lang  string
	Total int // lines in the whole file
	Start int // index of Lines[0] in the file, 0-based
	// Lines are the engine's tokenized output: HTML-escaped text where each
	// syntax token is wrapped as <i class=NAME>...</i>.
	Lines []string
	// Raw are the same lines as plain text, as the file holds them, cut on
	// newlines only (the line numbers search reports count the same way).
	Raw     []string
	Deleted bool // the file is gone from disk (only its diff remains)
	Image   bool // an image: no text to show
}

// UnsupportedError reports a file the engine will not render as text.
type UnsupportedError struct{ Msg string }

func (e *UnsupportedError) Error() string { return fmt.Sprintf("cannot show file: %s", e.Msg) }

// Navigator is what code navigation needs from the engine.
type Navigator interface {
	// Find fuzzy-matches file names, best first, at most limit results.
	Find(ctx context.Context, query string, limit int) (FindResponse, error)
	// Search greps the workspace.
	Search(ctx context.Context, opts SearchOpts) (SearchResponse, error)
	// File returns count lines of path starting at line index start.
	File(ctx context.Context, path string, start, count int) (FileChunk, error)
}

// DefQuery asks where a name is defined. Path is the workspace file the name
// was clicked in, so the engine can rank by what that file imports and where
// it lives; Qual is the identifier written before a dot (`pkg` in `pkg.Name`),
// when there is one. Line is the 1-based line of the name in that file as it
// is on disk, or 0 when unknown; it lets the engine tell which variable a
// `x.Name` selector starts from.
type DefQuery struct {
	Path string
	Word string
	Qual string
	Line int
}

// Definition is one place a name is declared.
type Definition struct {
	Path string
	Line int    // 1-based
	Text string // the declaring line, trimmed
}

// DefResponse lists the candidates best first.
type DefResponse struct {
	Defs []Definition
	// External names the package a qualified name belongs to when that
	// package is not part of the workspace (the standard library, a
	// dependency): there is nothing to open and nothing was guessed.
	External string
}

// Definer is implemented by an engine that can answer go-to-definition from
// its index alone. It is separate from Navigator so an engine without it
// still serves everything else; callers check for it with a type assertion.
type Definer interface {
	Definition(ctx context.Context, q DefQuery) (DefResponse, error)
}
