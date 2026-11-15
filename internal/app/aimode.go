package app

import (
	"fmt"
	"path/filepath"
	"slices"
	"time"
)

// Orchestrator (D-47, doc 17): the whole window swaps between Code and Orchestrator. Code is the editor
// with no AI in it. Orchestrator is the shown thread in the main area and the threads in the sidebar,
// on the side Files is on. AI tabs live in each folder's ai pane, which only Orchestrator shows, and
// each mode keeps its own focus, so going back and forth puts you where you were.

// toggleAIMode is Alt+A and the mode menu.
func (a *app) toggleAIMode() { a.setOrchestrator(!a.aiMode) }

// enterOrchestrator switches to Orchestrator, leaving what it shows as it is.
func (a *app) enterOrchestrator() {
	if a.aiMode {
		return
	}
	a.closeFind()
	a.codeTabFocused = a.tabFocused
	a.aiMode, a.tabFocused = true, false
	a.loadHistory(false)
}

// setOrchestrator switches modes. Coming in goes back to the session used last, in its own project.
func (a *app) setOrchestrator(on bool) {
	switch {
	case on == a.aiMode:
		return
	case !on:
		a.closeFind()
		a.aiMode = false
		for _, st := range a.dirs {
			if st.focus == st.ai {
				st.focus = st.codeFocus
				if st.focus == nil || st.focus == st.ai || !slices.Contains(st.panes(), st.focus) {
					st.focus = st.root.panes()[0]
				}
			}
		}
		a.tabFocused = a.codeTabFocused && a.tab() != nil
		return
	}
	a.enterOrchestrator()
	e := a.sessions.cur
	if e == nil || !slices.Contains(a.sessions.entries, e) || e.Hidden {
		e = nil
		for _, one := range a.sessions.entries {
			if !one.Hidden && (e == nil || one.Used.After(e.Used)) {
				e = one
			}
		}
	}
	a.sessions.cur = e
	if e == nil {
		a.selectASession()
		return
	}
	a.selectEntry(e)
	if e.awake() {
		a.openEntry(e)
	}
}

// aiSync keeps AI mode and the focused tab in step. A session that gets focus is the one shown, and a
// file that gets it (opened by name, say) belongs to the editor, so AI mode ends.
func (a *app) aiSync() {
	if !a.aiMode || !a.tabFocused || a.curChat() != nil { // The composer has the keys.
		return
	}
	switch it := a.tab(); {
	case it == nil:
		a.tabFocused = false
	case it.sess != nil:
		a.sessions.cur = it.sess
	default:
		a.setOrchestrator(false)
	}
}

// agentTab is the tab Ctrl+Space goes into: the shown session's in AI mode, or else the current one.
func (a *app) agentTab() *tabItem {
	if !a.aiMode {
		return a.tab()
	}
	if e := a.sessions.cur; e != nil {
		return e.tab
	}
	return nil
}

// enterTab focuses the agentTab.
func (a *app) enterTab() {
	if a.aiMode {
		a.openEntry(a.sessions.cur)
		return
	}
	a.focusTab()
}

// doInAIMode handles the keys that mean something else in AI mode. It reports whether it did.
func (a *app) doInAIMode(action string) bool {
	switch action {
	case "focus.next", "tab.enter": // There are two areas: the tree and the tool.
		if a.tabFocused {
			a.tabFocused, a.sessions.inDrawer = false, false
		} else if a.agentTab() != nil || a.curChat() != nil {
			a.enterTab()
		}
	case "tab.previous":
		a.stepSession(-1)
	case "tab.next":
		a.stepSession(1)
	case "view.terminal": // The thread's own terminal, in a drawer (O5).
		a.toggleDrawer()
	case "split.right", "split.down", "view.move", "file.new", "terminal.new":
		a.setOrchestrator(false)
		return false // Code things, done in Code.
	default:
		return false
	}
	return true
}

// stepSession shows the session above or below the shown one in the tree. A sleeping one is only
// shown: Enter resumes it.
func (a *app) stepSession(delta int) {
	var list []*sessionEntry
	for _, row := range a.aiRows() {
		if row.e != nil {
			list = append(list, row.e)
		}
	}
	if len(list) == 0 {
		return
	}
	i := (slices.Index(list, a.sessions.cur) + delta + len(list)) % len(list)
	if a.sessions.cur == nil && delta < 0 {
		i = len(list) - 1
	}
	e := list[i]
	a.selectEntry(e)
	if e.awake() {
		a.openEntry(e)
		return
	}
	a.sessions.cur, a.tabFocused = e, false
}

// drawAIMode draws the threads in the sidebar and the shown tool in the main area.
func (a *app) drawAIMode(st *dirState) {
	left, _, right := a.regions()
	style := a.th.border
	if !a.tabFocused {
		style = a.th.borderFocus
	}
	if left.w > 0 {
		line := left.x + left.w // The line is on the main area's side of the sidebar.
		if left.x > 0 {
			line = left.x - 1
		}
		a.fillBorder(rect{line, left.y, 1, left.h}, style)
	}
	a.put(left.x+1, left.y, left.x+left.w, a.viewIcon(viewAI)+" Threads", a.th.primary)
	a.fillBorder(rect{left.x, left.y + 1, left.w, 1}, style)
	a.drawSessions(rect{left.x + 1, left.y + 1, left.w - 2, left.h - 1})

	e := a.sessions.cur
	maxX := right.x + right.w
	title := "No session"
	if p := a.sessions.past; p != nil && e == nil {
		a.put(right.x+1, right.y, maxX, pastTitle(p), a.th.primary)
		a.fillBorder(rect{right.x, right.y + 1, right.w, 1}, a.th.border)
		a.drawPast(rect{right.x, right.y + 2, right.w, max(0, right.h-2)})
		return
	}
	if e != nil {
		title = e.marker() + " " + e.Name
		if e.tab != nil && e.tab.term != nil {
			if done, code := e.tab.term.Exited(); done {
				title += fmt.Sprintf(" [exit %d]", code)
			}
		}
	}
	x := a.put(right.x+1, right.y, maxX, title, a.th.primary)
	if e != nil {
		x = a.put(x, right.y, maxX, "  "+filepath.Base(e.home()), a.th.muted)
		if e.Worktree != "" {
			a.put(x, right.y, maxX, "  ⎇ "+e.Worktree, a.th.accent)
		}
	}
	a.fillBorder(rect{right.x, right.y + 1, right.w, 1}, a.th.border)
	content := rect{right.x, right.y + 2, right.w, max(0, right.h-2)}
	switch {
	case e == nil:
		a.put(content.x+1, content.y+1, maxX, either(len(a.sessions.history) > 0, "No thread open. Enter on one in History reads it, and n starts one.", "No threads yet. n starts one, from the sidebar."), a.th.muted)
		a.put(content.x+1, content.y+2, maxX, a.keyFor("ai.mode")+" goes back to Code.", a.th.muted)
	case e.chat != nil && e.chat.diff != nil:
		a.drawDiff(e, content)
	case e.chat != nil:
		a.drawChat(e, content)
	case e.tab == nil || e.tab.term == nil:
		a.put(content.x+1, content.y+1, maxX, e.Name+" is asleep, and Enter in the tree resumes it.", a.th.muted)
	default:
		it := e.tab
		if dh := e.drawerHeight(content.h); dh > 0 {
			content.h -= dh
			a.drawDrawer(e, rect{content.x, content.y + content.h, content.w, dh})
		}
		a.fitTerm(it, content)
		it.term.Draw(a.screen, content.x, content.y, content.w, content.h)
		a.paintTermSelection(it)
		if x, y, visible := it.term.Cursor(); visible && a.tabFocused && !a.drawerFocused() && a.overlayFree() {
			a.screen.ShowCursor(content.x+x, content.y+y)
		}
		if owner, p := a.findTab(it); owner == st {
			a.addTerminalHit(st, p, it, content)
		}
	}
}

// fitTerm tells a terminal tab the size it's drawn at.
func (a *app) fitTerm(it *tabItem, size rect) {
	if it.term == nil || (it.w == size.w && it.h == size.h) {
		return
	}
	it.term.Resize(size.w, size.h)
	it.w, it.h = size.w, size.h
	if it.sess != nil { // A tool redraws when resized, which isn't it working.
		it.sess.ignoreUntil = time.Now().Add(resizeNoise)
	}
}
