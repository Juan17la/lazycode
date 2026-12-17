package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Juan17la/lazycode/internal/editor"
	"github.com/Juan17la/lazycode/internal/session"
	"github.com/Juan17la/lazycode/internal/syntax"
	"github.com/gdamore/tcell/v2"
	"github.com/mattn/go-runewidth"
)

// A past session's turns, read only, laid out as a chat: History shows one this way.

type ciKind int

const (
	ciUser ciKind = iota
	ciText
	ciTool
)

// chatItem is one block of the chat.
type chatItem struct {
	kind         ciKind
	text         string
	tool, input  string
	result       string
	done, failed bool
	open         bool             // A tool call shows its output.
	code         [][]syntax.Class // Highlighting of text's lines, by rune, worked out once.
}

// chat is a past session's turns, as History shows them.
type chat struct {
	items     []*chatItem
	expandAll bool
}

// awake reports whether a thread is running in its tab.
func (e *sessionEntry) awake() bool { return e.tab != nil }

// claudeSaved reports whether Claude Code has saved a chat with this ID, so it can be resumed.
func claudeSaved(id string) string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	found, _ := filepath.Glob(filepath.Join(home, ".claude", "projects", "*", id+".jsonl"))
	if len(found) == 0 {
		return ""
	}
	return found[0]
}

// Drawing.

// chatLine is one screen line of the chat. A message starts with a mark in the gutter: ❯ for the user's,
// ● for the tool's answers. The user's messages sit on their own shade, so each turn starts plainly.
type chatLine struct {
	mark       string
	markStyle  tcell.Style
	text       string
	style      tcell.Style
	classes    []syntax.Class // Per rune, for code.
	styles     []tcell.Style  // Per rune, for markdown and tool lines: over style and classes.
	right      string         // Kept to the right edge, such as a tool's ✓.
	rightStyle tcell.Style
	fill       tcell.Color // A background behind the line: the user's own shade, or code's.
	inset      bool        // The fill starts at the text, not the gutter, as a block of code does.
	click      func()
}

// chatGutter is the columns before a chat line's text: a space, the mark, a space.
const chatGutter = 3

// chatMaxW is the widest a chat's column gets, so lines stay easy to read on a wide screen.
const chatMaxW = 110

// readable is the column a chat is drawn in: a margin on each side, centred once it reaches chatMaxW.
func readable(r rect) rect {
	pad := max(pick(r.w >= 60, 3, 1), (r.w-chatMaxW)/2)
	return rect{r.x + pad, r.y, r.w - 2*pad, r.h}
}

// itemsOf makes a saved session's turns into a chat's items.
func itemsOf(turns []session.Turn) []*chatItem {
	var items []*chatItem
	for _, t := range turns {
		switch t.Role {
		case "user":
			items = append(items, &chatItem{kind: ciUser, text: t.Text})
		case "assistant":
			items = append(items, &chatItem{kind: ciText, text: t.Text})
		default:
			items = append(items, &chatItem{kind: ciTool, tool: t.Text, done: true})
		}
	}
	return items
}

// chatLines lays a chat out at width columns of text. Tool calls in a row stay together, and a blank
// line sets apart everything else.
func (a *app) chatLines(c *chat, width int) []chatLine {
	var out []chatLine
	for n, it := range c.items {
		if n > 0 && !(it.kind == ciTool && c.items[n-1].kind == ciTool) { // Tool calls in a row stay together.
			out = append(out, chatLine{})
		}
		switch it.kind {
		case ciUser: // On their own shade, with a line of room above and below, so they read as yours.
			out = append(out, chatLine{fill: a.th.mine})
			for i, para := range strings.Split(it.text, "\n") {
				for j, line := range wrapText(para, width-1) {
					out = append(out, chatLine{mark: pick(i == 0 && j == 0, "❯", ""), markStyle: a.th.success, text: line, style: a.th.primary, fill: a.th.mine})
				}
			}
			out = append(out, chatLine{fill: a.th.mine})
		case ciText:
			out = append(out, a.markdown(it, width)...)
		case ciTool:
			mark, markStyle := "…", a.th.accent
			if it.done {
				mark, markStyle = pick(it.failed, "✗", "✓"), pick(it.failed, a.th.err, a.th.icon["green"])
			}
			it := it
			l := a.toolLine(it, it.open || c.expandAll)
			l.right, l.rightStyle, l.click = mark, markStyle, func() { it.open = !it.open }
			out = append(out, l)
			if (it.open || c.expandAll) && it.result != "" { // Output reads as code, on code's shade.
				out = append(out, a.outputLines(it)...)
			}
		}
	}
	return out
}

// drawChatLines draws chat lines from the one at first, as many as fit in area.
func (a *app) drawChatLines(lines []chatLine, area rect, first int) {
	maxX := area.x + area.w
	shades := !a.lowColour()
	for i := 0; i < area.h && first+i < len(lines); i++ {
		l := lines[first+i]
		y := area.y + i
		on := func(st tcell.Style) tcell.Style { return st }
		if l.fill != tcell.ColorDefault && shades {
			on = func(st tcell.Style) tcell.Style { return st.Background(l.fill) }
			from, to := area.x, maxX
			if l.inset {
				from, to = area.x+chatGutter-1, maxX-1
			}
			for x := from; x < to; x++ {
				a.screen.SetContent(x, y, ' ', nil, on(a.th.primary))
			}
		}
		a.put(area.x+1, y, area.x+chatGutter, l.mark, on(l.markStyle))
		textMax := maxX - 1
		if l.right != "" {
			rx := maxX - 1 - runewidth.StringWidth(l.right)
			a.put(rx, y, maxX, l.right, on(l.rightStyle))
			textMax = rx - 2
		}
		x := area.x + chatGutter
		if l.styles != nil {
			for j, ch := range []rune(l.text) {
				if x >= textMax {
					break
				}
				style := l.style
				if j < len(l.styles) {
					style = l.styles[j]
				}
				a.screen.SetContent(x, y, ch, nil, on(style))
				x += max(1, runewidth.RuneWidth(ch))
			}
		} else if l.classes == nil {
			a.put(x, y, textMax, l.text, on(l.style))
		} else {
			for j, ch := range []rune(l.text) {
				if x >= textMax {
					break
				}
				style := l.style
				if j < len(l.classes) && l.classes[j] != syntax.None {
					style = a.cellStyle(editor.Cell{}, l.classes[j])
				}
				a.screen.SetContent(x, y, ch, nil, on(style))
				x += max(1, runewidth.RuneWidth(ch))
			}
		}
		if l.click != nil {
			click := l.click
			a.hits = append(a.hits, hit{area: rect{area.x, y, area.w, 1}, click: func(int, int, tcell.ModMask) { click() }})
		}
	}
}

// tokens is a count as 200K or 1M.
func tokens(n int) string {
	if n >= 1000000 {
		return fmt.Sprintf("%dM", n/1000000)
	}
	return fmt.Sprintf("%dK", n/1000)
}

func oneLine(s string) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	if r := []rune(s); len(r) > 70 {
		s = string(r[:70]) + "…"
	}
	return s
}
