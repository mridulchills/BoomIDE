// Package hunkpatch builds the patch text the engine's hunk endpoint applies:
// a whole hunk, or only the changed lines the reviewer picked. It is pure text
// work with no I/O.
//
// The engine applies a patch with `git apply --cached` to stage and with
// `--cached -R` to unstage, so the two actions need opposite treatment of the
// lines that were not picked:
//
//	stage    (diff is worktree vs index) an unpicked addition is left out of the
//	         patch; an unpicked deletion becomes context, so the line stays.
//	unstage  (diff is index vs HEAD, applied in reverse) an unpicked addition
//	         becomes context, so it stays in the index; an unpicked deletion is
//	         left out, so it stays deleted.
package hunkpatch

import (
	"strconv"
	"strings"

	"px0/internal/tui/engine"
)

// Build returns the patch for the rows of h chosen by picked, and whether it
// changes anything. A nil picked chooses every changed row; otherwise picked
// holds indexes into h.Rows, and indexes of context rows are ignored.
func Build(h engine.Hunk, picked map[int]bool, action engine.HunkAction) (string, bool) {
	stage := action == engine.HunkStage
	var body strings.Builder
	var oldN, newN int
	changed, all := false, true
	emit := func(i int) {
		r := h.Rows[i]
		take := picked == nil || picked[i]
		switch r.Kind {
		case engine.Context:
			body.WriteString(" " + r.Text + "\n")
			oldN++
			newN++
		case engine.Add:
			switch {
			case take:
				body.WriteString("+" + r.Text + "\n")
				newN++
				changed = true
			case stage:
				all = false // left out
			default:
				body.WriteString(" " + r.Text + "\n") // stays in the index
				oldN++
				newN++
				all = false
			}
		case engine.Del:
			switch {
			case take:
				body.WriteString("-" + r.Text + "\n")
				oldN++
				changed = true
			case stage:
				body.WriteString(" " + r.Text + "\n") // stays in the file
				oldN++
				newN++
				all = false
			default:
				all = false // stays deleted
			}
		}
	}
	for i := 0; i < len(h.Rows); {
		if picked == nil || h.Rows[i].Kind == engine.Context {
			emit(i) // a whole hunk keeps git's own line order
			i++
			continue
		}
		// A change block: git emits its deletions, then its additions. Write
		// them in the side-by-side pairs the reviewer picked from (the k-th
		// deletion, then the k-th addition), so a line kept as context stays
		// in its place next to the lines picked around it.
		dels := i
		for i < len(h.Rows) && h.Rows[i].Kind == engine.Del {
			i++
		}
		adds := i
		for i < len(h.Rows) && h.Rows[i].Kind == engine.Add {
			i++
		}
		nDel, nAdd := adds-dels, i-adds
		for k := 0; k < nDel || k < nAdd; k++ {
			if k < nDel {
				emit(dels + k)
			}
			if k < nAdd {
				emit(adds + k)
			}
		}
	}
	if !changed {
		return "", false
	}
	oldStart, newStart := h.OldStart, h.NewStart
	if !all {
		// A partial patch is applied alone onto the current index, so both
		// sides start where the index lines do.
		if stage {
			newStart = oldStart
		} else {
			oldStart = newStart
		}
	}
	head := "@@ -" + strconv.Itoa(oldStart) + "," + strconv.Itoa(oldN) +
		" +" + strconv.Itoa(newStart) + "," + strconv.Itoa(newN) + " @@"
	if h.Section != "" {
		head += " " + h.Section
	}
	return head + "\n" + strings.TrimSuffix(body.String(), "\n"), true
}
