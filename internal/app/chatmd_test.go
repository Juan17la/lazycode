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

func TestThreadCommands(t *testing.T) {
	a := &app{}
	c := &chat{}
	e := &sessionEntry{chat: c}
	e.Harness = "Claude Code"
	a.sessions.entries = []*sessionEntry{e}
	if a.threadCommand(c, "hello /model") || a.threadCommand(c, "/compact") {
		t.Fatal("only /model and /effort are LazyCode's")
	}
	for name, want := range map[string]string{"opus 5.5": "claude-opus-5-5", "Sonnet-5": "claude-sonnet-5", "haiku-5-5": "claude-haiku-5-5", "opus": "opus"} {
		if got := a.findModel(e, name); got != want {
			t.Errorf("%q: %q, want %q", name, got, want)
		}
	}
	if !a.threadCommand(c, "/model sonnet 5.5") || c.model != "claude-sonnet-5-5" || e.Model != "claude-sonnet-5-5" {
		t.Fatalf("/model: %q %q", c.model, e.Model)
	}
	if n := len(c.items); n == 0 || c.items[n-1].text != "Model: Sonnet 5.5" {
		t.Errorf("the chat says the model: %v", c.items)
	}
	if !a.threadCommand(c, "/model") || a.switcher == nil || a.switcher.title != "Model" {
		t.Error("/model alone lists the models")
	}
	c.busy = true // Effort restarts the tool: not while it works.
	if !a.threadCommand(c, "/effort high") || c.effort != "" {
		t.Errorf("busy: %q", c.effort)
	}
	if !a.threadCommand(c, "/effort huge") || !strings.Contains(a.message, "one of low, medium, high") {
		t.Errorf("a wrong level: %q", a.message)
	}
}
