package app

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Juan17la/lazycode/internal/session"
	"github.com/gdamore/tcell/v2"
)

// History (doc 17, O2): every tool's past sessions, under the threads in Orchestrator's sidebar. A
// past session is read in the main area, and Enter on it again resumes it, which makes it a thread.
// Pinning, renaming or archiving one does too, so that what's done to it is saved. Nothing is ever
// written to a tool's own files (Q-60).

// historyKey is the History heading's row key. It starts folded, as it can be long.
const historyKey = "h:"

// readHistory is replaced by the tests, so that they never read the real tools' files.
var readHistory = session.AllHistory

// loadHistory reads the history in the background, once, or again when asked to.
func (a *app) loadHistory(again bool) {
	s := &a.sessions
	if s.histReading || (s.histRead && !again) {
		return
	}
	s.histReading = true
	var dirs []string
	for _, p := range a.projects {
		dirs = append(dirs, p.Dirs...)
	}
	go func() {
		past := readHistory(dirs)
		a.post(func() {
			s.history, s.histReading, s.histRead = past, false, true
			a.requestRedraw()
		})
	}()
}

// historyRows is the History heading and, unfolded, the past sessions that aren't threads yet.
func (a *app) historyRows() []aiRow {
	s := &a.sessions
	known := map[string]bool{}
	for _, e := range s.entries {
		known[e.Harness+" "+e.ID] = true
	}
	var list []aiRow
	for i := range s.history {
		if p := &s.history[i]; !known[p.Harness+" "+p.ID] {
			list = append(list, aiRow{label: p.Title, depth: 1, past: p})
		}
	}
	if len(list) == 0 {
		return nil // Not read yet, or nothing new in it.
	}
	rows := []aiRow{{key: historyKey, label: fmt.Sprintf("History (%d)", len(list))}}
	if s.folded[historyKey] {
		return rows
	}
	return append(rows, list...)
}

// showPast reads a past session into the main area.
func (a *app) showPast(p *session.Past) {
	turns, err := session.Read(*p)
	if err != nil {
		a.message = "Can't read " + p.Title + ": " + err.Error()
		return
	}
	s := &a.sessions
	s.past, s.turns, s.scroll, s.cur = p, turns, 0, nil
	a.tabFocused = false
}

// adopt makes a past session a thread, so it can be resumed and what's done to it is kept.
func (a *app) adopt(p *session.Past) *sessionEntry {
	e := &sessionEntry{Session: session.Session{ID: p.ID, Name: p.Title, Harness: p.Harness, Dir: p.Dir, Created: p.Updated, Past: true}}
	a.sessions.entries = append(a.sessions.entries, e)
	if a.sessions.past == p {
		a.sessions.past = nil
	}
	a.saveSessions()
	return e
}

// entryOf is the selected row's thread, adopting a past session if that's what's selected.
func (a *app) entryOf(row aiRow) *sessionEntry {
	if row.past != nil {
		return a.adopt(row.past)
	}
	return row.e
}

// resumes reports whether opening this entry again resumes its chat.
func (e *sessionEntry) resumes(h session.Harness) bool {
	return len(h.ResumeArgs) > 0 && (e.Past || h.CanResume())
}

// forkRow starts a new thread from the selected one's chat, where the tool can fork.
func (a *app) forkRow(row aiRow) {
	name, tool, dir, id := "", "", "", ""
	switch {
	case row.past != nil:
		name, tool, dir, id = row.past.Title, row.past.Harness, row.past.Dir, row.past.ID
	case row.e != nil:
		name, tool, dir, id = row.e.Name, row.e.Harness, row.e.Dir, row.e.ID
	default:
		return
	}
	h, ok := a.harness(tool)
	switch {
	case !ok || len(h.ForkArgs) == 0:
		a.message = tool + " can't fork a session."
		return
	case row.e != nil && !row.e.resumes(h):
		a.message = row.e.Name + " was never saved by " + tool + ", so there's nothing to fork."
		return
	}
	newID, err := session.NewID()
	if err != nil {
		a.message = err.Error()
		return
	}
	e := &sessionEntry{Session: session.Session{ID: newID, Name: "Fork of " + name, Harness: tool, Dir: dir, Created: time.Now()}}
	if !inDir(a.dirPath(), dir) {
		a.moveToPath(dir)
	}
	started := false
	if a.native(e) {
		started = a.startChat(e, h, id)
	} else {
		started = a.launch(e, h, h.Fork(id, newID), false)
	}
	if started {
		a.sessions.entries = append(a.sessions.entries, e)
		a.sessions.past = nil
		a.saveSessions()
		a.selectEntry(e)
	}
}

// pinRow pins or unpins the selected thread, which lists it first.
func (a *app) pinRow(row aiRow) {
	if e := a.entryOf(row); e != nil {
		e.Pinned = !e.Pinned
		a.saveSessions()
		a.selectEntry(e)
		a.message = e.Name + either(e.Pinned, " is pinned.", " is unpinned.")
	}
}

// searchThreads is / in the sidebar: every thread and past session, by title, tool and folder.
func (a *app) searchThreads() {
	type found struct {
		e *sessionEntry
		p *session.Past
	}
	var all []found
	sw := &switcher{title: "Find a thread"}
	for _, e := range a.sessions.entries {
		if !e.isShell && !e.Hidden {
			all = append(all, found{e: e})
			sw.labels = append(sw.labels, e.marker()+" "+e.Name+"  · "+e.Harness+" · "+e.Dir)
		}
	}
	for _, row := range a.historyRowsUnfolded() {
		all = append(all, found{p: row.past})
		sw.labels = append(sw.labels, "◷ "+row.past.Title+"  · "+row.past.Harness+" · "+row.past.Dir)
	}
	if len(all) == 0 {
		a.message = "No threads or history yet."
		return
	}
	sw.pick = func(i int) {
		if f := all[i]; f.e != nil {
			a.selectEntry(f.e)
			a.openEntry(f.e)
		} else {
			a.fold(historyKey, false)
			a.selectPast(f.p)
			a.showPast(f.p)
		}
	}
	a.switcher = sw
}

func (a *app) historyRowsUnfolded() []aiRow {
	folded := a.sessions.folded[historyKey]
	a.fold(historyKey, false)
	defer a.fold(historyKey, folded)
	return slices.DeleteFunc(a.historyRows(), func(r aiRow) bool { return r.past == nil })
}

func (a *app) selectPast(p *session.Past) {
	if i := slices.IndexFunc(a.aiRows(), func(r aiRow) bool { return r.past == p }); i >= 0 {
		a.sessions.sel = i
	}
}

// drawPast draws a past session's chat, which is read only.
func (a *app) drawPast(content rect) {
	s := &a.sessions
	maxX := content.x + content.w
	width := max(10, content.w-10)
	var lines []struct {
		who  string
		text string
	}
	for _, t := range s.turns {
		who := map[string]string{"user": "you", "assistant": strings.ToLower(strings.Fields(s.past.Harness)[0]), "tool": "▸"}[t.Role]
		if t.Role == "tool" {
			lines = append(lines, struct{ who, text string }{who, "Used " + t.Text})
			continue
		}
		for i, para := range strings.Split(t.Text, "\n") {
			for j, line := range wrapText(para, width) {
				w := ""
				if i == 0 && j == 0 {
					w = who
				}
				lines = append(lines, struct{ who, text string }{w, line})
			}
		}
		lines = append(lines, struct{ who, text string }{})
	}
	rows := max(1, content.h-2)
	s.scroll = max(0, min(s.scroll, len(lines)-rows))
	hint := "Enter in the sidebar resumes it · f forks it · p pins it · Del archives it"
	a.put(content.x+1, content.y, maxX, hint, a.th.muted)
	for i := 0; i < rows && s.scroll+i < len(lines); i++ {
		l := lines[s.scroll+i]
		y := content.y + 2 + i
		style := a.th.accent
		if l.who == "you" {
			style = a.th.success
		}
		a.put(content.x+1, y, content.x+9, l.who, style)
		a.put(content.x+9, y, maxX, l.text, pick(l.who == "▸", a.th.muted, a.th.primary))
	}
	a.hits = append(a.hits, hit{area: content, click: func(int, int, tcell.ModMask) {}, wheel: func(delta int) { s.scroll += 3 * delta }})
}

// pastTitle is the main area's title for a past session.
func pastTitle(p *session.Past) string {
	return "◷ " + p.Title + "  · " + p.Harness + " · " + filepath.Base(p.Dir) + " · " + p.Updated.Format("2006-01-02")
}

func pick[T any](cond bool, yes, no T) T {
	if cond {
		return yes
	}
	return no
}
