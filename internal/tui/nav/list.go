package nav

// list is a cursor and a scroll offset over n rows. Rows the caller marks
// unselectable (file headers in search results) are skipped by the cursor.
type list struct {
	cur, top int
}

func (l *list) reset() { l.cur, l.top = 0, 0 }

// move shifts the cursor by delta selectable rows, stopping at the ends.
func (l *list) move(delta, n int, selectable func(int) bool) {
	if n == 0 {
		l.cur = 0
		return
	}
	step := 1
	if delta < 0 {
		step, delta = -1, -delta
	}
	for ; delta > 0; delta-- {
		i := l.cur + step
		for i >= 0 && i < n && selectable != nil && !selectable(i) {
			i += step
		}
		if i < 0 || i >= n {
			break
		}
		l.cur = i
	}
}

// goTo puts the cursor on the first (last=false) or last selectable row.
func (l *list) goTo(last bool, n int, selectable func(int) bool) {
	if last {
		l.cur = n
		l.move(-1, n+1, selectable)
		return
	}
	l.cur = -1
	l.move(1, n, selectable)
	l.cur = max(l.cur, 0)
}

// clamp keeps the cursor on a row after the rows changed, preferring a
// selectable one.
func (l *list) clamp(n int, selectable func(int) bool) {
	if n == 0 {
		l.reset()
		return
	}
	l.cur = min(max(l.cur, 0), n-1)
	if selectable != nil && !selectable(l.cur) {
		l.goTo(false, n, selectable)
	}
}

// ensure scrolls so the cursor is inside a window of h rows over n rows.
func (l *list) ensure(h, n int) {
	if h <= 0 {
		return
	}
	switch {
	case l.cur < l.top:
		l.top = l.cur
	case l.cur >= l.top+h:
		l.top = l.cur - h + 1
	}
	l.top = min(max(l.top, 0), max(n-h, 0))
}

// scroll moves the window without moving the cursor.
func (l *list) scroll(delta, h, n int) {
	l.top = min(max(l.top+delta, 0), max(n-h, 0))
}
