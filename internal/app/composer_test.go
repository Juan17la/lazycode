package app

import (
	"testing"

	"github.com/Juan17la/lazycode/internal/agent"
)

func TestComposerLines(t *testing.T) {
	c := &chat{input: []rune("hello there world\nsecond")}
	c.lines = wrapSpans(c.input, 12) // "hello there " | "world" | "second"
	if len(c.lines) != 3 {
		t.Fatalf("lines: %v", c.lines)
	}
	c.cursor = len(c.input) // The end: the last line, not the first's width past it.
	if got := spanAt(c.lines, c.cursor); got != 2 {
		t.Errorf("the end is on line %d", got)
	}
	if !c.moveLine(-1) || c.cursor != 17 { // Column 6 of "world", which is 5 wide: its end.
		t.Errorf("up: %d", c.cursor)
	}
	if !c.moveLine(-1) || c.cursor != 5 {
		t.Errorf("up again: %d", c.cursor)
	}
	if c.moveLine(-1); c.moveLine(-1) {
		t.Error("nothing above the first line")
	}
	if got := c.posAt(c.lines[0], 99); got != 11 { // Past a wrapped line's end: before the space it broke at.
		t.Errorf("past the end: %d", got)
	}
	if got := c.posAt(c.lines[1], 2); got != 14 {
		t.Errorf("column 2 of line 2: %d", got)
	}

	c.cursor = 8 // In "there".
	c.selectWord()
	if c.selected() != "there" {
		t.Errorf("word: %q", c.selected())
	}
	c.insert("you")
	if string(c.input) != "hello you world\nsecond" || c.selecting {
		t.Errorf("typing replaces: %q", string(c.input))
	}
	c.anchor, c.cursor, c.selecting = 0, 6, true
	if !c.cutSel() || string(c.input) != "you world\nsecond" || c.cursor != 0 {
		t.Errorf("cut: %q %d", string(c.input), c.cursor)
	}
}

func TestUsageCounting(t *testing.T) {
	a := &app{}
	c := &chat{}
	e := &sessionEntry{chat: c}
	e.Harness = "Claude Code"
	// Claude Code reports running totals: each turn counts what grew.
	a.noteTurn(e, agent.Event{Kind: agent.Done, Cost: 0.25, Tokens: agent.Tokens{In: 100, Out: 50}, Millis: 2000})
	a.noteTool(e, "Bash")
	a.noteTurn(e, agent.Event{Kind: agent.Done, Cost: 0.75, Tokens: agent.Tokens{In: 300, Out: 80, CacheRead: 1000}, Millis: 1000})
	if s := c.stats; s.Turns != 2 || s.Cost != 0.75 || s.Tokens != (agent.Tokens{In: 300, Out: 80, CacheRead: 1000}) || s.Tools != 1 || s.Millis != 3000 {
		t.Fatalf("thread: %+v", s)
	}
	// Started over lower, as after a restart: the turn counts whole.
	a.noteTurn(e, agent.Event{Kind: agent.Done, Cost: 0.1, Tokens: agent.Tokens{In: 10}})
	if c.stats.Cost != 0.85 || c.stats.Tokens.In != 310 {
		t.Errorf("restart: %+v", c.stats)
	}
	// Another tool reports each turn's own.
	o := &sessionEntry{chat: &chat{}}
	o.Harness = "Codex"
	a.noteTurn(o, agent.Event{Kind: agent.Done, PerTurn: true, Tokens: agent.Tokens{In: 5, Out: 5}})
	a.noteTurn(o, agent.Event{Kind: agent.Done, PerTurn: true, Tokens: agent.Tokens{In: 5, Out: 5}, IsError: true})
	if s := o.chat.stats; s.Turns != 2 || s.Tokens.Total() != 20 || s.Errors != 1 {
		t.Errorf("per turn: %+v", s)
	}
	l := a.usageLog()
	if l.Providers["Claude Code"].Turns != 3 || l.Providers["Codex"].Turns != 2 || l.Tools["Bash"] != 1 || l.Days[today()].Turns != 5 {
		t.Errorf("log: %+v %+v", l.Providers, l.Days)
	}
	lines := a.usageStats(e)
	found := map[string]string{}
	for _, s := range lines {
		found[s.label] = s.value
	}
	if found["Claude Code"] != "60% · 1.4K tokens · $0.85" || found["Codex"] != "40% · 20 tokens" || found["Bash"] != "100% · 1 calls" {
		t.Errorf("shares: %q %q %q", found["Claude Code"], found["Codex"], found["Bash"])
	}
}
