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

// periods are History's groups, newest first. The later ones start folded, so the list stays short.
var periods = []string{"Today", "Yesterday", "This week", "This month", "Earlier"}

// period is which of periods a time falls in.
func period(t, now time.Time) int {
	y, m, d := now.Date()
	today := time.Date(y, m, d, 0, 0, 0, 0, now.Location())
	switch {
	case !t.Before(today):
		return 0
	case !t.Before(today.AddDate(0, 0, -1)):
		return 1
	case !t.Before(today.AddDate(0, 0, -6)):
		return 2
	case !t.Before(today.AddDate(0, 0, -30)):
		return 3
	}
	return 4
}

func periodKey(i int) string { return historyKey + periods[i] }

// pastRows are the past sessions that aren't threads yet, newest first.
func (a *app) pastRows() []aiRow {
	s := &a.sessions
	known := map[string]bool{}
	for _, e := range s.entries {
		known[e.Harness+" "+e.ID] = true
		if e.ToolID != "" { // The tool's own ID: OpenCode's History lists its sessions without the ses_.
			known[e.Harness+" "+e.ToolID] = true
			known[e.Harness+" "+strings.TrimPrefix(e.ToolID, "ses_")] = true
		}
	}
	var list []aiRow
	for i := range s.history {
		if p := &s.history[i]; !known[p.Harness+" "+p.ID] {
			list = append(list, aiRow{label: p.Title, depth: 2, past: p})
		}
	}
	slices.SortStableFunc(list, func(l, r aiRow) int { return r.past.Updated.Compare(l.past.Updated) })
	return list
}

// historyRows is the History heading and, unfolded, the past sessions, under a heading per period.
func (a *app) historyRows() []aiRow {
	s := &a.sessions
	list := a.pastRows()
	if len(list) == 0 {
		return nil // Not read yet, or nothing new in it.
	}
	rows := []aiRow{{key: historyKey, label: fmt.Sprintf("History (%d)", len(list))}}
	if s.folded[historyKey] {
		return rows
	}
	now := time.Now()
	for i := 0; i < len(list); {
		at := period(list[i].past.Updated, now)
		end := i
		for end < len(list) && period(list[end].past.Updated, now) == at {
			end++
		}
		rows = append(rows, aiRow{key: periodKey(at), label: fmt.Sprintf("%s  %d", periods[at], end-i), depth: 1})
		if !s.folded[periodKey(at)] {
			rows = append(rows, list[i:end]...)
		}
		i = end
	}
	return rows
}

// showPast reads a past session into the main area.
func (a *app) showPast(p *session.Past) {
	turns, err := session.Read(*p)
	if err != nil {
		a.message = "Can't read " + p.Title + ": " + err.Error()
		return
	}
	s := &a.sessions
	s.past, s.pastChat, s.scroll, s.cur = p, &chat{items: itemsOf(turns)}, 0, nil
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

// resumes reports whether opening this entry again resumes its chat. Claude Code saves a chat with
// its first message, so one closed before that starts again; a tool that makes its own IDs needs to
// have told us this one's.
func (e *sessionEntry) resumes(h session.Harness) bool {
	switch {
	case len(h.ResumeArgs) == 0 || !e.Past && !h.CanResume():
		return false
	case h.LearnsID():
		return e.toolID(h) != ""
	case e.Harness == "Claude Code" && !e.Past:
		return claudeSaved(e.ID) != ""
	}
	return true
}

// toolID is the ID the tool knows the thread by, if it isn't ours. OpenCode's History has its IDs
// without the ses_ that it takes.
func (e *sessionEntry) toolID(h session.Harness) string {
	switch {
	case e.ToolID != "":
		return e.ToolID
	case e.Past && h.LearnsID():
		return "ses_" + strings.TrimPrefix(e.ID, "ses_")
	}
	return ""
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
		if e.listed() {
			all = append(all, found{e: e})
			sw.labels = append(sw.labels, e.marker()+" "+e.Name+"  · "+e.Harness+" · "+e.Dir)
		}
	}
	for _, row := range a.pastRows() {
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
			a.fold(periodKey(period(f.p.Updated, time.Now())), false)
			a.selectPast(f.p)
			a.showPast(f.p)
		}
	}
	a.switcher = sw
}

func (a *app) selectPast(p *session.Past) {
	a.setTab(tabThreads)
	if i := slices.IndexFunc(a.aiRows(), func(r aiRow) bool { return r.past == p }); i >= 0 {
		a.sessions.sel = i
	}
}

// drawPast draws a past session's chat, which is read only, from its start.
func (a *app) drawPast(content rect) {
	s := &a.sessions
	content = readable(content)
	maxX := content.x + content.w
	lines := a.chatLines(nil, s.pastChat, strings.ToLower(strings.Fields(s.past.Harness)[0]), max(10, content.w-chatGutter-3))
	rows := max(1, content.h-2)
	s.scroll = max(0, min(s.scroll, len(lines)-rows))
	a.drawChatLines(lines, rect{content.x, content.y, content.w, rows}, s.scroll)
	a.hits = append(a.hits, hit{area: content, click: func(int, int, tcell.ModMask) {}, wheel: func(delta int) { s.scroll += 3 * delta }})
	// What can be done with it, under a rule, where a thread has its composer.
	a.fillLine(rect{content.x, content.y + content.h - 2, content.w, 1}, a.th.border)
	x := a.put(content.x+1, content.y+content.h-1, maxX, " ◷ Read only ", a.pill("muted"))
	a.put(x+1, content.y+content.h-1, maxX, "Enter in the sidebar resumes it · f forks it · p pins it · Del archives it", a.th.muted)
}

// pastTitle is the main area's title for a past session.
func pastTitle(p *session.Past) string {
	return "◷ " + p.Title + "  · " + p.Harness + " · " + filepath.Base(p.Dir) + " · " + p.Updated.Format("2006-01-02")
}

// when is a time, short enough for a sidebar row: the time today, the day this week, else the date.
func when(t, now time.Time) string {
	y1, m1, d1 := t.Date()
	y2, m2, d2 := now.Date()
	switch {
	case t.IsZero():
		return ""
	case y1 == y2 && m1 == m2 && d1 == d2:
		return t.Format("15:04")
	case now.Sub(t) < 6*24*time.Hour:
		return t.Format("Mon")
	case y1 == y2:
		return t.Format("Jan 2")
	}
	return t.Format("Jan 2006")
}

func pick[T any](cond bool, yes, no T) T {
	if cond {
		return yes
	}
	return no
}
