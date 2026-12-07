package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/Juan17la/lazycode/internal/agent"
	"github.com/Juan17la/lazycode/internal/git"
	"github.com/gdamore/tcell/v2"
)

// Changes and review (doc 17, O4): a chat keeps what each file held before each turn that edited it,
// so the sidebar lists the files the thread changed, Enter shows the diff in the main area, a line of
// it can be commented on to the agent, and a turn can be undone. The Todo section is the agent's list.
// ponytail: it's kept in memory, for the chat while it runs, and only edits made by the edit tools are
// seen, not what a command changes. Saving it with the session and asking git for the rest are the upgrades.

// The sidebar's section headings, as row keys.
const changesKey, todoKey = "c:", "t:"

// changedFile is a file the thread edited, and what it held before each turn that did.
type changedFile struct {
	path     string
	versions []version
}

type version struct {
	turn   int
	tool   string  // The tool call that took it, so a denied edit is dropped.
	before *[]byte // Nil: it didn't exist.
}

type todo struct{ text, status string }

// diffView is a changed file's diff, shown in the main area instead of the chat.
type diffView struct {
	file     *changedFile
	from     int // The version it starts at, or -1 for all of them, up to now.
	lines    []string
	sel, top int
}

// noteEdit keeps what a file held before this turn's first edit of it.
func (c *chat) noteEdit(ev agent.Event) {
	i := slices.IndexFunc(c.changed, func(f *changedFile) bool { return f.path == ev.Path })
	if i < 0 {
		c.changed = append(c.changed, &changedFile{path: ev.Path})
		i = len(c.changed) - 1
	}
	f := c.changed[i]
	if n := len(f.versions); n > 0 && f.versions[n-1].turn == c.turn {
		return
	}
	f.versions = append(f.versions, version{turn: c.turn, tool: ev.ID, before: ev.Before})
}

// dropEdit forgets an edit that didn't happen, because it was denied or failed.
func (c *chat) dropEdit(id string) {
	for _, f := range c.changed {
		if n := len(f.versions); n > 0 && f.versions[n-1].tool == id {
			f.versions = f.versions[:n-1]
		}
	}
	c.changed = slices.DeleteFunc(c.changed, func(f *changedFile) bool { return len(f.versions) == 0 })
}

// noteTodos follows the agent's list: TodoWrite gives all of it, and TaskCreate and TaskUpdate one at a time.
// ponytail: tasks are taken to be numbered from 1 in the order they're made, as Claude Code does.
func (c *chat) noteTodos(tool string, raw json.RawMessage) {
	switch tool {
	case "TodoWrite":
		var in struct {
			Todos []struct{ Content, Status string }
		}
		if json.Unmarshal(raw, &in) == nil {
			c.todos = nil
			for _, t := range in.Todos {
				c.todos = append(c.todos, todo{t.Content, t.Status})
			}
		}
	case "TaskCreate":
		var in struct{ Subject string }
		if json.Unmarshal(raw, &in) == nil && in.Subject != "" {
			c.todos = append(c.todos, todo{in.Subject, "pending"})
		}
	case "TaskUpdate":
		var in struct {
			ID     string `json:"taskId"`
			Status string `json:"status"`
		}
		if json.Unmarshal(raw, &in) != nil {
			return
		}
		if n, err := strconv.Atoi(in.ID); err == nil && n >= 1 && n <= len(c.todos) && in.Status != "" {
			c.todos[n-1].status = in.Status
		}
	}
}

func todoMark(status string) string {
	switch status {
	case "completed":
		return "✓"
	case "in_progress":
		return "◐"
	case "deleted":
		return "✗"
	}
	return "○"
}

// threadRows are the shown chat's Changes and Todo sections, for the sidebar.
func (a *app) threadRows() []aiRow {
	c := a.curChat()
	if c == nil {
		return nil
	}
	var rows []aiRow
	if len(c.changed) > 0 {
		rows = append(rows, aiRow{key: changesKey, label: fmt.Sprintf("Changes (%d)", len(c.changed))})
		if !a.sessions.folded[changesKey] {
			for _, f := range c.changed {
				rows = append(rows, aiRow{label: filepath.Base(f.path), depth: 1, change: f})
			}
		}
	}
	if len(c.todos) > 0 {
		rows = append(rows, aiRow{key: todoKey, label: "Todo"})
		if !a.sessions.folded[todoKey] {
			for i := range c.todos {
				rows = append(rows, aiRow{label: c.todos[i].text, depth: 1, todo: &c.todos[i]})
			}
		}
	}
	return rows
}

// openDiff shows a changed file's diff, over all the thread's turns.
func (a *app) openDiff(f *changedFile) {
	c := a.curChat()
	if c == nil {
		return
	}
	c.diff = &diffView{file: f, from: -1, lines: []string{"Reading…"}}
	a.loadDiff(c)
	a.tabFocused = true
}

// loadDiff works out the diff for what the view is set to, in the background.
func (a *app) loadDiff(c *chat) {
	d := c.diff
	f := d.file
	from := max(0, d.from)
	before := f.versions[from].before
	var after *[]byte
	if d.from >= 0 && d.from+1 < len(f.versions) {
		after = f.versions[d.from+1].before
	}
	go func() {
		old, now := []byte(nil), []byte(nil)
		if before != nil {
			old = *before
		}
		if after != nil {
			now = *after
		} else if data, err := os.ReadFile(f.path); err == nil {
			now = data
		}
		text, err := git.DiffText(context.Background(), old, now)
		a.post(func() {
			if c.diff != d {
				return
			}
			switch {
			case err != nil:
				d.lines = []string{"Can't show the diff: " + shown(err.Error())}
			case text == "":
				d.lines = []string{"No changes: it's as it was."}
			default:
				d.lines = strings.Split(strings.TrimSuffix(text, "\n"), "\n")
			}
			d.sel = min(d.sel, len(d.lines)-1)
			a.requestRedraw()
		})
	}()
}

// diffLine is the line a diff row is in the file: its new number, or the old one for a removed line.
func diffLine(lines []string, at int) (n int, removed, ok bool) {
	old, now := 0, 0
	for i, l := range lines[:at+1] {
		switch {
		case strings.HasPrefix(l, "@@"):
			var a, b int
			if _, err := fmt.Sscanf(l, "@@ -%d", &a); err != nil {
				return 0, false, false
			}
			if _, rest, found := strings.Cut(l, " +"); found {
				fmt.Sscanf(rest, "%d", &b) //nolint:errcheck // 0 shows it isn't known.
			}
			old, now = a-1, b-1
			if i == at {
				return 0, false, false
			}
		case strings.HasPrefix(l, "-"):
			old++
			if i == at {
				return old, true, true
			}
		case strings.HasPrefix(l, "+"):
			now++
		case strings.HasPrefix(l, "\\"): // "No newline at end of file".
			if i == at {
				return 0, false, false
			}
		default:
			old++
			now++
		}
	}
	return now, false, now > 0
}

// diffKey is the diff view's keys.
func (a *app) diffKey(e *sessionEntry, name string) {
	c := e.chat
	d := c.diff
	page := 20
	switch name {
	case "esc", "q":
		c.diff = nil
	case "up", "k":
		d.sel = max(0, d.sel-1)
	case "down", "j":
		d.sel = min(len(d.lines)-1, d.sel+1)
	case "pgup", "pgdn":
		d.sel = max(0, min(len(d.lines)-1, d.sel+pick(name == "pgup", -page, page)))
	case "home", "g":
		d.sel = 0
	case "end", "G":
		d.sel = len(d.lines) - 1
	case "t":
		d.from++
		if d.from >= len(d.file.versions) {
			d.from = -1
		}
		d.sel, d.top = 0, 0
		a.loadDiff(c)
	case "c", "enter":
		a.commentOn(e)
	default:
		a.message = "c comments on the line · t goes through the turns · Esc goes back to the chat"
	}
}

// commentOn asks for a comment on the diff's selected line, and sends it, with the line, as the next message.
func (a *app) commentOn(e *sessionEntry) {
	c := e.chat
	d := c.diff
	n, removed, ok := diffLine(d.lines, d.sel)
	if !ok {
		a.message = "Pick a line of the diff to comment on."
		return
	}
	where := fmt.Sprintf("%s, line %d", displayPath(e.Dir, d.file.path), n)
	if removed {
		where += " (a line taken out)"
	}
	line := d.lines[d.sel]
	a.ask1Line("Comment on "+where+":", "", func(text string) {
		if e.chat != c {
			return
		}
		a.sendChat(c, fmt.Sprintf("About %s:\n```\n%s\n```\n%s", where, line, text))
		a.message = pick(c.busy && len(c.queue) > 0, "Queued for when this turn ends.", "Sent.")
	})
}

func (a *app) drawDiff(e *sessionEntry, r rect) {
	c := e.chat
	d := c.diff
	maxX := r.x + r.w
	turn := "all turns"
	if d.from >= 0 {
		v := d.file.versions[d.from]
		turn = fmt.Sprintf("turn %d", v.turn)
		if v.turn >= 1 && v.turn <= len(c.prompts) {
			turn += ": " + oneLine(c.prompts[v.turn-1])
		}
	}
	x := a.put(r.x+1, r.y, maxX, displayPath(e.Dir, d.file.path)+" · "+turn, a.th.accent)
	a.put(x, r.y, maxX, "   c comment · t turn · Esc chat", a.th.muted)
	body := rect{r.x, r.y + 1, r.w, max(0, r.h-1)}
	if c.pendingApproval() != nil {
		a.put(r.x+1, body.y, maxX, "Claude Code is asking to run something: Esc goes back to answer.", a.th.success)
		body.y, body.h = body.y+1, max(0, body.h-1)
	}
	d.sel = max(0, min(d.sel, len(d.lines)-1))
	if d.sel < d.top {
		d.top = d.sel
	}
	if d.sel >= d.top+body.h {
		d.top = d.sel - body.h + 1
	}
	for i := 0; i < body.h && d.top+i < len(d.lines); i++ {
		l := d.lines[d.top+i]
		style := a.th.primary
		switch {
		case strings.HasPrefix(l, "@@"):
			style = a.th.accent
		case strings.HasPrefix(l, "+"):
			style = a.th.success
		case strings.HasPrefix(l, "-"):
			style = a.th.err
		case strings.HasPrefix(l, "\\"):
			style = a.th.muted
		}
		if d.top+i == d.sel && a.tabFocused {
			style = a.th.active
		}
		a.put(r.x+1, body.y+i, maxX, shown(l), style)
	}
	top := d.top
	a.hits = append(a.hits, hit{area: body,
		click: func(_, y int, _ tcell.ModMask) {
			d.sel = max(0, min(len(d.lines)-1, top+y-body.y))
			a.tabFocused = true
		},
		wheel: func(delta int) { d.sel = max(0, min(len(d.lines)-1, d.sel+3*delta)) }})
}

// Undo.

// chooseUndo lists the turns that changed files, newest first, and puts the files back to before the
// one picked, once that's confirmed.
func (a *app) chooseUndo() {
	e, c := a.sessions.cur, a.curChat()
	switch {
	case c == nil:
		a.message = "This thread is in its tool's own screen: use the tool's commands there."
		return
	case c.busy:
		a.message = "Wait for the turn to end, or interrupt it, first."
		return
	}
	count := map[int]int{}
	for _, f := range c.changed {
		for _, v := range f.versions {
			count[v.turn]++
		}
	}
	var turns []int
	for t := range count {
		turns = append(turns, t)
	}
	if len(turns) == 0 {
		a.message = "Nothing to undo: this chat hasn't edited any files."
		return
	}
	slices.Sort(turns)
	slices.Reverse(turns)
	var labels []string
	for _, t := range turns {
		label := fmt.Sprintf("Turn %d", t)
		if t >= 1 && t <= len(c.prompts) {
			label += ": " + oneLine(c.prompts[t-1])
		}
		labels = append(labels, label)
	}
	a.switcher = &switcher{title: "Undo back to before", labels: labels, pick: func(i int) {
		t := turns[i]
		files := 0
		for _, f := range c.changed {
			if slices.ContainsFunc(f.versions, func(v version) bool { return v.turn >= t }) {
				files++
			}
		}
		a.ask(fmt.Sprintf("Put %d %s back as they were before turn %d? What changed in them since is lost.", files, pick(files == 1, "file", "files"), t),
			choice{'y', "Put back", func() { a.undoTo(e, t) }},
			choice{'n', "Cancel", func() {}})
	}}
}

// undoTo puts every file the chat changed back to before turn t. A file with unsaved edits in the
// editor is left alone, and named.
func (a *app) undoTo(e *sessionEntry, t int) {
	c := e.chat
	if c == nil || c.busy {
		return
	}
	unsaved := map[string]bool{}
	for f := range a.openFiles() {
		unsaved[f.Path] = f.Modified()
	}
	var done, failed []string
	for _, f := range c.changed {
		i := slices.IndexFunc(f.versions, func(v version) bool { return v.turn >= t })
		if i < 0 {
			continue
		}
		name := displayPath(e.Dir, f.path)
		if unsaved[f.path] {
			failed = append(failed, name+" (unsaved in the editor)")
			continue
		}
		var err error
		if b := f.versions[i].before; b == nil {
			if err = os.Remove(f.path); errors.Is(err, fs.ErrNotExist) {
				err = nil
			}
		} else {
			err = os.WriteFile(f.path, *b, 0o644)
		}
		if err != nil {
			failed = append(failed, name+" ("+err.Error()+")")
			continue
		}
		f.versions = f.versions[:i]
		done = append(done, name)
	}
	c.changed = slices.DeleteFunc(c.changed, func(f *changedFile) bool { return len(f.versions) == 0 })
	c.diff = nil
	note := fmt.Sprintf("Put back %d %s to before turn %d.", len(done), pick(len(done) == 1, "file", "files"), t)
	if len(failed) > 0 {
		note += " Not put back: " + strings.Join(failed, ", ") + "."
	}
	c.items = append(c.items, &chatItem{kind: ciNote, text: note})
	if len(done) > 0 { // The tool would otherwise think its edits are still there.
		c.told = fmt.Sprintf("(I undid your edits from turn %d on: %s %s before it.)\n\n",
			t, strings.Join(done, ", "), pick(len(done) == 1, "is back as it was", "are back as they were"))
	}
	a.message = note
}

// The sidebar rows' drawing.

func (a *app) drawThreadRow(row aiRow, x, y, maxX int, selected bool) {
	switch {
	case row.change != nil:
		mark := "M "
		if row.change.versions[0].before == nil {
			mark = "A "
		}
		if _, err := os.Stat(row.change.path); errors.Is(err, fs.ErrNotExist) {
			mark = "D "
		}
		style := pick(selected, a.th.active, a.th.primary)
		x = a.put(x, y, maxX, mark, pick(selected, a.th.active, pick(mark == "D ", a.th.err, a.th.success)))
		a.put(x, y, maxX, row.label, style)
	case row.todo != nil:
		style := pick(selected, a.th.active, pick(row.todo.status == "completed", a.th.muted, a.th.primary))
		a.put(x, y, maxX, todoMark(row.todo.status)+" "+row.todo.text, style)
	}
}
