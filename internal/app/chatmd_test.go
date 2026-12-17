package app

import (
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"
)

func TestInlineMarkdown(t *testing.T) {
	st := mdStyles{text: tcell.StyleDefault, bold: tcell.StyleDefault.Bold(true), italic: tcell.StyleDefault.Italic(true),
		both: tcell.StyleDefault.Bold(true).Italic(true), strike: tcell.StyleDefault.StrikeThrough(true),
		code: tcell.StyleDefault.Foreground(tcell.ColorOrange), link: tcell.StyleDefault.Underline(true), shaded: true}
	s := inline("a **bold** and `go test` with *it* in snake_case, 2 * 3, [the docs](https://x.y) ~~old~~ done", st)
	if got, want := string(s.text), "a bold and  go test  with it in snake_case, 2 * 3, the docs old done"; got != want {
		t.Fatalf("text %q, want %q", got, want)
	}
	styleOf := func(word string) tcell.Style {
		i := strings.Index(string(s.text), word)
		return s.styles[len([]rune(string(s.text)[:i]))]
	}
	for word, want := range map[string]tcell.Style{"bold": st.bold, "go test": st.code, "it ": st.italic, "snake_case": st.text, "the docs": st.link, "old done": st.strike, "done": st.text, "a ": st.text} {
		if got := styleOf(word); got != want {
			t.Errorf("%q: %v, want %v", word, got, want)
		}
	}
	if got := string(inline("a lone * and _ stay", st).text); got != "a lone * and _ stay" {
		t.Errorf("lone markers: %q", got)
	}
}

func TestBlockMarkdown(t *testing.T) {
	for line, want := range map[string]string{"- one": "• ", "  * two": "◦ ", "3. three": "3. ", "- [x] done": "☑ "} {
		if _, marker, _, ok := listItem(line); !ok || marker != want {
			t.Errorf("%q: %q %v", line, marker, ok)
		}
	}
	if _, _, _, ok := listItem("not a list"); ok {
		t.Error("prose is a list")
	}
	if !rule("---") || !rule("* * *") || rule("--") {
		t.Error("rules")
	}
	if !tableDivider(tableCells("|---|:--:|")) || tableDivider(tableCells("| a | b |")) {
		t.Error("table divider")
	}
	for _, c := range []struct{ tool, kind string }{{"Bash", "command"}, {"bash", "command"}, {"Read", "read"}, {"Edit", "change"}, {"MultiEdit", "change"}, {"WebFetch", "web"}, {"Task", "agent"}, {"mcp.x", ""}} {
		if got := toolKind(c.tool); got != c.kind {
			t.Errorf("%s: %q, want %q", c.tool, got, c.kind)
		}
	}
	lines := wrapStyled(inline("aaa bbb ccc", mdStyles{}), 7)
	if len(lines) != 2 || string(lines[0].text) != "aaa bbb" || string(lines[1].text) != "ccc" {
		t.Errorf("wrap: %v", lines)
	}
}
