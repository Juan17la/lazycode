package app

import (
	"slices"
	"strings"

	"github.com/Juan17la/lazycode/internal/keymap"
	"github.com/gdamore/tcell/v2"
	"github.com/mattn/go-runewidth"
)

// textField is text being written in place: several lines, wrapped, with a cursor that moves. Enter
// starts a new line, as it does in any editor: Alt+Enter and Shift+Enter don't reach LazyCode in
// every terminal, so a field never needs them. What it's for decides how it's left or saved.
type textField struct {
	text   []rune
	cursor int
	top    int    // The first line shown.
	lines  []span // As last drawn, for Up, Down, Home and End.
}

// span is one line of a field on screen: runes from to to of its text, without the line break.
type span struct{ from, to int }

func newField(text string) *textField {
	r := []rune(text)
	return &textField{text: r, cursor: len(r)}
}

func (f *textField) String() string { return string(f.text) }

func (f *textField) insert(text string) {
	r := []rune(strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n"))
	f.text = slices.Insert(f.text, f.cursor, r...)
	f.cursor += len(r)
}

// edit takes an editing key, and reports whether it was one.
func (f *textField) edit(ev *tcell.EventKey) bool {
	switch name := keymap.Name(ev); name {
	case "enter", "alt+enter", "shift+enter", "ctrl+j":
		f.insert("\n")
	case "backspace":
		if f.cursor > 0 {
			f.text = slices.Delete(f.text, f.cursor-1, f.cursor)
			f.cursor--
		}
	case "delete":
		if f.cursor < len(f.text) {
			f.text = slices.Delete(f.text, f.cursor, f.cursor+1)
		}
	case "left":
		f.cursor = max(0, f.cursor-1)
	case "right":
		f.cursor = min(len(f.text), f.cursor+1)
	case "up", "down":
		f.moveLine(pick(name == "up", -1, 1))
	case "home", "ctrl+a":
		if len(f.lines) > 0 {
			f.cursor = f.lines[f.line()].from
		}
	case "end", "ctrl+e":
		if len(f.lines) > 0 {
			f.cursor = f.lines[f.line()].to
		}
	case "ctrl+u":
		f.text, f.cursor = nil, 0
	default:
		if ev.Key() != tcell.KeyRune || ev.Modifiers()&(tcell.ModCtrl|tcell.ModAlt) != 0 {
			return false
		}
		f.insert(string(ev.Rune()))
	}
	return true
}

// wrapSpans cuts text into lines at most width columns wide, between words where it can, keeping
// where each line starts so the cursor can be placed.
func wrapSpans(text []rune, width int) []span {
	width = max(1, width)
	var out []span
	for start := 0; start <= len(text); {
		end := start
		for end < len(text) && text[end] != '\n' {
			end++
		}
		for from := start; ; {
			w, i, space := 0, from, -1
			for ; i < end; i++ {
				cw := runewidth.RuneWidth(text[i])
				if w+cw > width {
					break
				}
				w += cw
				if text[i] == ' ' {
					space = i
				}
			}
			if i >= end {
				out = append(out, span{from, end})
				break
			}
			if space >= from {
				i = space + 1
			}
			i = max(i, from+1) // A rune wider than the line still moves on.
			out = append(out, span{from, i})
			from = i
		}
		start = end + 1
	}
	return out
}

// line is the line the cursor is on: the last one starting at or before it.
func (f *textField) line() int {
	at := 0
	for i, l := range f.lines {
		if l.from <= f.cursor {
			at = i
		}
	}
	return at
}

// moveLine moves the cursor to the line above or below, keeping its column.
func (f *textField) moveLine(delta int) {
	if len(f.lines) == 0 {
		return
	}
	cur := f.lines[f.line()]
	col := runewidth.StringWidth(string(f.text[cur.from:f.cursor]))
	next := f.line() + delta
	if next < 0 || next >= len(f.lines) {
		f.cursor = pick(delta < 0, 0, len(f.text))
		return
	}
	f.placeAt(f.lines[next], col)
}

// placeAt puts the cursor on line l, at the column col or its end.
func (f *textField) placeAt(l span, col int) {
	w := 0
	f.cursor = l.from
	for f.cursor < l.to && w+runewidth.RuneWidth(f.text[f.cursor]) <= col {
		w += runewidth.RuneWidth(f.text[f.cursor])
		f.cursor++
	}
}

// drawField draws a field on its own shade, so it reads as somewhere to type. Focused, it scrolls to
// the cursor and shows it. A click calls clicked, then puts the cursor where it landed.
func (a *app) drawField(f *textField, r rect, focused bool, placeholder string, clicked func()) {
	if r.w < 3 || r.h < 1 {
		return
	}
	shade := a.th.primary
	if !a.lowColour() {
		shade = shade.Background(a.th.mine)
	}
	for y := r.y; y < r.y+r.h; y++ {
		for x := r.x; x < r.x+r.w; x++ {
			a.screen.SetContent(x, y, ' ', nil, shade)
		}
	}
	textW := r.w - 2
	f.lines = wrapSpans(f.text, textW)
	cur := f.line()
	if focused {
		f.top = max(0, min(f.top, cur, len(f.lines)-r.h))
		if cur >= f.top+r.h {
			f.top = cur - r.h + 1
		}
	} else {
		f.top = 0
	}
	for i := 0; i < r.h && f.top+i < len(f.lines); i++ {
		l := f.lines[f.top+i]
		a.put(r.x+1, r.y+i, r.x+r.w, string(f.text[l.from:l.to]), shade)
	}
	if len(f.text) == 0 {
		a.put(r.x+1, r.y, r.x+r.w, runewidth.Truncate(placeholder, textW, "…"), shade.Foreground(fgOf(a.th.muted)))
	}
	if f.top+r.h < len(f.lines) {
		a.put(r.x+r.w-2, r.y+r.h-1, r.x+r.w, "↓", shade.Foreground(fgOf(a.th.accent)))
	}
	if focused {
		l := f.lines[cur]
		a.screen.ShowCursor(r.x+1+runewidth.StringWidth(string(f.text[l.from:f.cursor])), r.y+cur-f.top)
	}
	a.hits = append(a.hits, hit{area: r, click: func(x, y int, _ tcell.ModMask) {
		if clicked != nil {
			clicked()
		}
		if i := f.top + y - r.y; i >= 0 && i < len(f.lines) {
			f.placeAt(f.lines[i], x-r.x-1)
		}
	}, wheel: func(delta int) { f.top = max(0, f.top+delta) }})
}

// fgOf is a style's foreground colour.
func fgOf(s tcell.Style) tcell.Color {
	fg, _, _ := s.Decompose()
	return fg
}

// textBox is a window over everything with a field in it, for text that's written once and sent,
// such as a note for a pipeline's agents. Ctrl+S or its Save button saves; Enter is a new line.
type textBox struct {
	title string
	help  string // What to write, above the field.
	field *textField
	done  func(text string)
}

func (a *app) askText(title, help, text string, done func(string)) {
	a.box = &textBox{title: title, help: help, field: newField(text), done: done}
}

func (a *app) saveBox() {
	b := a.box
	a.box = nil
	b.done(strings.TrimSpace(b.field.String()))
}

func (a *app) handleBoxKey(ev *tcell.EventKey) {
	switch keymap.Name(ev) {
	case "esc":
		a.box = nil
	case "ctrl+s":
		a.saveBox()
	default:
		a.box.field.edit(ev)
	}
}

// drawBox draws the text box over everything, and keeps every click for itself so nothing under it
// changes while it's open.
func (a *app) drawBox(w, h int) {
	b := a.box
	bw := max(20, min(84, w-4))
	inner := bw - 4
	var help []string
	if b.help != "" {
		help = wrapText(b.help, inner)
	}
	fieldH := max(3, min(10, h-10-len(help)))
	bh := min(h-2, len(help)+pick(len(help) > 0, 1, 0)+fieldH+7) // Borders, padding, the field, the rule and buttons.
	x0, y0 := (w-bw)/2, max(0, (h-bh)/2)
	a.hits = append(a.hits[:0], hit{area: rect{0, 0, w, h}, click: func(int, int, tcell.ModMask) {}})
	a.frame(rect{x0, y0, bw, bh}, a.th.borderFocus)
	maxX := x0 + bw - 1
	a.put(x0+2, y0, maxX-4, " "+b.title+" ", a.th.accent)
	a.put(x0+bw-4, y0, maxX, " ✗ ", a.th.err)
	a.hits = append(a.hits, hit{area: rect{x0 + bw - 4, y0, 3, 1}, click: func(int, int, tcell.ModMask) { a.box = nil }})

	y := y0 + 2
	for _, line := range help {
		a.put(x0+2, y, maxX-1, line, a.th.muted)
		y++
	}
	if len(help) > 0 {
		y++
	}
	fieldH = max(1, min(fieldH, y0+bh-5-y))
	a.drawField(b.field, rect{x0 + 2, y, inner, fieldH}, true, "Type here…", nil)

	ry := y0 + bh - 3
	a.modalRule(x0, ry, bw)
	x := x0 + 2
	for _, btn := range []struct {
		key, label string
		style      tcell.Style
		run        func()
	}{{"Ctrl+S", "Save", a.th.accent, a.saveBox}, {"Esc", "Cancel", a.th.primary, func() { a.box = nil }}} {
		start := x
		x = a.put(x, ry+1, maxX, "[", a.th.muted)
		x = a.put(x, ry+1, maxX, btn.key+" ", a.th.accent)
		x = a.put(x, ry+1, maxX, btn.label, btn.style.Bold(true))
		x = a.put(x, ry+1, maxX, "]", a.th.muted)
		a.hits = append(a.hits, hit{area: rect{start, ry + 1, x - start, 1}, click: func(int, int, tcell.ModMask) { btn.run() }})
		x += 2
	}
	tip := "Enter new line"
	a.put(max(x+1, maxX-1-runewidth.StringWidth(tip)), ry+1, maxX-1, tip, a.th.muted)
}
