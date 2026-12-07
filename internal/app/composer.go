package app

import (
	"slices"
	"unicode"

	"github.com/mattn/go-runewidth"
)

// The composer's lines and selection. Its lines are wrapped as the field's are (wrapSpans), so the
// cursor, Up and Down, and the mouse all agree with what's drawn.

// spanAt is the line pos is on: the last one starting at or before it.
func spanAt(lines []span, pos int) int {
	at := 0
	for i, l := range lines {
		if l.from <= pos {
			at = i
		}
	}
	return at
}

// posAt is the place in the input at column col of line l, or the line's end.
func (c *chat) posAt(l span, col int) int {
	w, pos := 0, l.from
	for pos < l.to && c.input[pos] != '\n' && w+runewidth.RuneWidth(c.input[pos]) <= col {
		w += runewidth.RuneWidth(c.input[pos])
		pos++
	}
	// A wrapped line's last rune is the space it broke at: the cursor stays before it, on this line.
	if pos == l.to && pos > l.from && pos < len(c.input) && c.input[pos-1] == ' ' {
		pos--
	}
	return pos
}

// moveLine moves the cursor a line up or down, keeping its column. It reports whether there was a
// line to go to.
func (c *chat) moveLine(delta int) bool {
	if len(c.lines) == 0 {
		return false
	}
	cur := spanAt(c.lines, c.cursor)
	next := cur + delta
	if next < 0 || next >= len(c.lines) {
		return false
	}
	col := runewidth.StringWidth(string(c.input[c.lines[cur].from:c.cursor]))
	c.cursor = c.posAt(c.lines[next], col)
	return true
}

// lineEnds are the start and end of the line the cursor is on.
func (c *chat) lineEnds() (int, int) {
	if len(c.lines) == 0 {
		return 0, len(c.input)
	}
	l := c.lines[spanAt(c.lines, c.cursor)]
	end := l.to
	if end > l.from && end < len(c.input) && (c.input[end-1] == ' ' || c.input[end-1] == '\n') {
		end--
	}
	return l.from, end
}

// selRange is what's selected, from and to, if anything is.
func (c *chat) selRange() (int, int, bool) {
	if !c.selecting || c.anchor == c.cursor {
		return 0, 0, false
	}
	c.anchor = max(0, min(c.anchor, len(c.input)))
	return min(c.anchor, c.cursor), max(c.anchor, c.cursor), true
}

// selected is the selected text.
func (c *chat) selected() string {
	from, to, ok := c.selRange()
	if !ok {
		return ""
	}
	return string(c.input[from:to])
}

// cutSel deletes what's selected, and reports whether anything was.
func (c *chat) cutSel() bool {
	from, to, ok := c.selRange()
	c.selecting = false
	if !ok {
		return false
	}
	c.input = slices.Delete(c.input, from, to)
	c.cursor = from
	return true
}

// selectWord selects the word the cursor is in.
func (c *chat) selectWord() {
	in := func(i int) bool {
		return i >= 0 && i < len(c.input) && (unicode.IsLetter(c.input[i]) || unicode.IsDigit(c.input[i]) || c.input[i] == '_')
	}
	from, to := c.cursor, c.cursor
	for in(from - 1) {
		from--
	}
	for in(to) {
		to++
	}
	c.anchor, c.cursor, c.selecting = from, to, to > from
}
