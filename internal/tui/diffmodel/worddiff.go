package diffmodel

import (
	"unicode"
	"unicode/utf8"
)

// Span is a half-open byte range [Start, End) of a line's text.
type Span struct{ Start, End int }

// maxTokens bounds the quadratic token alignment; longer lines get no
// intra-line emphasis (the whole line is already tinted).
const maxTokens = 600

type token struct {
	start, end int
	text       string
}

func class(r rune) int {
	switch {
	case unicode.IsSpace(r):
		return 1
	case unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_':
		return 2
	}
	return 3 // punctuation: one token per rune
}

// tokenize splits s into runs of word characters, runs of whitespace, and
// single punctuation runes.
func tokenize(s string) []token {
	var out []token
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		c := class(r)
		j := i + size
		if c != 3 {
			for j < len(s) {
				r2, size2 := utf8.DecodeRuneInString(s[j:])
				if class(r2) != c {
					break
				}
				j += size2
			}
		}
		out = append(out, token{i, j, s[i:j]})
		i = j
	}
	return out
}

// WordDiff finds the words that differ between an old and a new line and
// returns their byte spans in each. It returns nil spans when the lines share
// no words, since emphasizing everything says nothing.
func WordDiff(oldText, newText string) (oldSpans, newSpans []Span) {
	a, b := tokenize(oldText), tokenize(newText)
	if len(a) > maxTokens || len(b) > maxTokens || len(a) == 0 || len(b) == 0 {
		return nil, nil
	}
	// Longest common subsequence over tokens.
	n, m := len(a), len(b)
	lcs := make([][]int, n+1)
	for i := range lcs {
		lcs[i] = make([]int, m+1)
	}
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if a[i].text == b[j].text {
				lcs[i][j] = lcs[i+1][j+1] + 1
			} else if lcs[i+1][j] >= lcs[i][j+1] {
				lcs[i][j] = lcs[i+1][j]
			} else {
				lcs[i][j] = lcs[i][j+1]
			}
		}
	}
	commonA := make([]bool, n)
	commonB := make([]bool, m)
	sharedWord := false
	for i, j := 0, 0; i < n && j < m; {
		switch {
		case a[i].text == b[j].text:
			commonA[i], commonB[j] = true, true
			if class([]rune(a[i].text)[0]) != 1 {
				sharedWord = true
			}
			i++
			j++
		case lcs[i+1][j] >= lcs[i][j+1]:
			i++
		default:
			j++
		}
	}
	if !sharedWord {
		return nil, nil
	}
	return spansOf(a, commonA), spansOf(b, commonB)
}

// spansOf merges runs of non-common tokens into spans. Whitespace between two
// changed tokens joins them into one span; whitespace-only changes still show.
func spansOf(toks []token, common []bool) []Span {
	var out []Span
	for i := 0; i < len(toks); i++ {
		if common[i] {
			continue
		}
		start, end := toks[i].start, toks[i].end
		for i+1 < len(toks) {
			if !common[i+1] {
				end = toks[i+1].end
				i++
				continue
			}
			// bridge a single common whitespace token between changed tokens
			if i+2 < len(toks) && !common[i+2] && class([]rune(toks[i+1].text)[0]) == 1 {
				end = toks[i+2].end
				i += 2
				continue
			}
			break
		}
		out = append(out, Span{start, end})
	}
	return out
}
