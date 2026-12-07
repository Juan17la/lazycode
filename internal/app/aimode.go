package app

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Juan17la/lazycode/internal/project"
	"github.com/Juan17la/lazycode/internal/session"
	"github.com/gdamore/tcell/v2"
	"github.com/mattn/go-runewidth"
)

// Orchestrator (D-47, doc 17): the whole window swaps between Code and Orchestrator. Code is the editor
// with no AI in it. Orchestrator is the shown thread in the main area and the threads in the sidebar,
// on the side Files is on. AI tabs live in each folder's ai pane, which only Orchestrator shows, and
// each mode keeps its own focus, so going back and forth puts you where you were.

// orchPlace is what Orchestrator showed when it was left, so coming back puts you where you were. Code
// can change sessions.cur in the meantime (a terminal opened there is shown as a thread), so it's kept here.
type orchPlace struct {
	saved      bool // Orchestrator has been left in this run.
	pipe       bool // The pipeline was shown.
	cur        *sessionEntry
	past       *session.Past
	tabFocused bool
	inDrawer   bool
}

// toggleAIMode is Alt+A and the mode menu.
func (a *app) toggleAIMode() { a.setOrchestrator(!a.aiMode) }

// enterOrchestrator switches to Orchestrator, leaving what it shows as it is.
func (a *app) enterOrchestrator() {
	a.closePage()
	if a.aiMode {
		return
	}
	a.closeFind()
	a.codeTabFocused = a.tabFocused
	a.aiMode, a.tabFocused = true, false
	a.loadHistory(false)
}

// setOrchestrator switches modes. Coming in goes back to what was shown when it was left. The first time,
// it goes to the session used last, in its own project.
func (a *app) setOrchestrator(on bool) {
	a.closePage()
	switch {
	case on == a.aiMode:
		return
	case !on:
		s := &a.sessions
		s.place = orchPlace{saved: true, pipe: a.pipeOn(), cur: s.cur, past: s.past, tabFocused: a.tabFocused, inDrawer: s.inDrawer}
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
	if a.backTo() {
		return
	}
	e := a.sessions.cur
	if e == nil || !slices.Contains(a.sessions.entries, e) || e.Hidden {
		e = nil
		for _, one := range a.sessions.entries {
			if one.listed() && (e == nil || one.Used.After(e.Used)) {
				e = one
			}
		}
	}
	a.sessions.cur, a.sessions.past = e, nil
	if e == nil {
		a.selectASession()
		return
	}
	a.selectEntry(e)
	if e.awake() {
		a.openEntry(e)
	}
}

// backTo shows what Orchestrator showed when it was left, if that's still there, and reports whether it
// did. A sleeping thread is only shown, and an awake one is opened as it's opened from the list.
func (a *app) backTo() bool {
	s := &a.sessions
	p := s.place
	switch {
	case !p.saved:
		return false
	case p.pipe:
		if a.pipe == nil {
			return false
		}
		s.cur, s.past = nil, nil
	case p.cur != nil:
		if !slices.Contains(s.entries, p.cur) || p.cur.Hidden {
			return false
		}
		s.cur, s.past = p.cur, nil
		a.selectEntry(p.cur)
		if p.cur.awake() {
			a.openEntry(p.cur)
		}
	case p.past != nil:
		i := slices.IndexFunc(s.history, func(h session.Past) bool { return h.Harness == p.past.Harness && h.ID == p.past.ID })
		if i < 0 {
			return false
		}
		a.showPast(&s.history[i])
		if s.past != &s.history[i] { // It couldn't be read.
			return false
		}
	default: // Nothing was shown.
		s.cur, s.past = nil, nil
	}
	a.tabFocused, s.inDrawer = p.tabFocused, p.inDrawer
	return true
}

// aiSync keeps AI mode and the focused tab in step. A session that gets focus is the one shown, and a
// file that gets it (opened by name, say) belongs to the editor, so AI mode ends.
func (a *app) aiSync() {
	if !a.aiMode || !a.tabFocused || a.curChat() != nil || a.pipeOn() { // The composer has the keys.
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
	if a.pipeOn() {
		a.tabFocused = true
		return
	}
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
		} else if a.agentTab() != nil || a.curChat() != nil || a.pipeOn() {
			a.enterTab()
		}
	case "tab.previous":
		a.stepSession(-1)
	case "tab.next":
		a.stepSession(1)
	case "view.terminal": // The thread's own terminal, in a drawer (O5).
		a.toggleDrawer()
	case "tab.close": // What's open here is a thread or the pipeline, not a tab.
		switch {
		case a.sessions.cur != nil:
			a.closeThread()
		case a.pipeOn():
			a.closePipeline()
		default:
			return false
		}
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
	for _, row := range a.threadRowsAll() {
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
	a.drawSidebarFrame(left, style)

	if a.pipeOn() {
		a.drawPipe(right)
		return
	}
	e := a.sessions.cur
	maxX := right.x + right.w
	// The header's order of priority: the name, cut at half the row so a long one leaves room for the
	// rest, its worktree, the buttons, and last the folder, which is cut first.
	short := func(x int, name string) string {
		return runewidth.Truncate(name, max(10, right.w/2)-(x-right.x), "…")
	}
	if p := a.sessions.past; p != nil && e == nil {
		x := a.put(right.x+1, right.y, maxX-1, short(right.x+1, "◷ "+p.Title), a.th.primary.Bold(true))
		bx := a.headerButtons(right.y, x+2, maxX-1, a.threadButtons(false))
		x = a.put(x, right.y, bx-1, "  "+p.Harness+" · "+project.Collapse(p.Dir), a.th.muted)
		a.putRight(right.y, x+2, bx-1, p.Updated.Format("Mon 2 Jan 2006, 15:04"), a.th.muted)
		a.fillBorder(rect{right.x, right.y + 1, right.w, 1}, a.th.border)
		a.drawPast(rect{right.x, right.y + 2, right.w, max(0, right.h-2)})
		return
	}
	x := a.put(right.x+1, right.y, maxX-1, "No thread open", a.th.muted)
	if e != nil {
		x = a.put(right.x+1, right.y, maxX-1, e.marker()+" ", a.th.accent)
		x = a.put(x, right.y, maxX-1, short(x, e.Name), a.th.primary.Bold(true))
		if e.tab != nil && e.tab.term != nil {
			if done, code := e.tab.term.Exited(); done {
				x = a.put(x, right.y, maxX-1, fmt.Sprintf(" [exit %d]", code), a.th.err)
			}
		}
		if e.Worktree != "" {
			x = a.put(x, right.y, maxX-1, "  ⎇ "+e.Worktree, a.th.icon["purple"])
		}
	}
	bx := a.headerButtons(right.y, x+2, maxX-1, a.threadButtons(e != nil))
	if e != nil {
		where := project.Collapse(e.home())
		if !strings.HasPrefix(e.Name, e.Harness) {
			where = e.Harness + " · " + where
		}
		x = a.put(x, right.y, bx-1, "  "+where, a.th.muted)
	}
	if e != nil && !e.Created.IsZero() {
		a.putRight(right.y, x+2, bx-1, "started "+e.Created.Format("Mon 2 Jan, 15:04"), a.th.muted)
	}
	a.fillBorder(rect{right.x, right.y + 1, right.w, 1}, a.th.border)
	content := rect{right.x, right.y + 2, right.w, max(0, right.h-2)}
	switch {
	case e == nil:
		a.put(content.x+1, content.y+1, maxX, either(len(a.sessions.history) > 0 || len(a.sessions.entries) > 0, "No thread open. Pick one from the list, or ✚ New thread starts one.", "No threads yet. ✚ New thread starts one."), a.th.muted)
		a.put(content.x+1, content.y+2, maxX, a.keyFor("ai.mode")+" goes back to Code.", a.th.muted)
	case e.chat != nil && e.chat.diff != nil:
		a.drawDiff(e, content)
	case e.chat != nil:
		a.drawChat(e, readable(content))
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

// headerButton is a button at the right end of a header row.
type headerButton struct {
	label, short string // short is used when the labels don't all fit.
	style        tcell.Style
	run          func()
}

// threadButtons are the header's: a new thread, the pipeline, and closing the open thread.
func (a *app) threadButtons(open bool) []headerButton {
	buttons := []headerButton{
		{" ✚ New thread ", " ✚ ", a.th.accent, a.openSessionPicker},
		{" ⛓ Pipeline ", " ⛓ ", a.th.icon["cyan"], a.showPipeline},
		{" ▤ Usage ", " ▤ ", a.th.icon["purple"], a.toggleUsage},
	}
	if open {
		buttons = append(buttons, headerButton{" × Close ", " × ", a.th.muted, a.closeThread})
	}
	return buttons
}

// headerButtons draws buttons ending at maxX, as many as fit after minX, and returns where they start.
// The last button is the one kept to the right edge.
func (a *app) headerButtons(y, minX, maxX int, buttons []headerButton) int {
	full := 0
	for _, b := range buttons {
		full += runewidth.StringWidth(b.label) + 1
	}
	short := full > (maxX-minX)/2 // The labels take at most half the row, leaving the rest to what it's about.
	x := maxX
	for _, b := range slices.Backward(buttons) {
		label := b.label
		if short && b.short != "" {
			label = b.short
		}
		w := runewidth.StringWidth(label)
		if x-w < minX {
			break
		}
		x -= w
		a.put(x, y, x+w, label, b.style)
		run := b.run
		a.hits = append(a.hits, hit{area: rect{x, y, w, 1}, click: func(int, int, tcell.ModMask) { run() }})
		x--
	}
	return x
}

// closeThread puts the open thread to sleep and closes it. Its chat is kept, and selecting it again
// picks up where it left off. A chat in the middle of a turn is asked about first.
func (a *app) closeThread() {
	e := a.sessions.cur
	if e == nil {
		return
	}
	done := func() {
		e.stopChat()
		e.closeDrawer()
		if e.tab != nil {
			a.sleepEntry(e)
		}
		if a.sessions.cur == e {
			a.sessions.cur = nil
		}
		a.tabFocused = false
		a.saveSessions()
		a.message = "Closed " + e.Name + ". Select it in the list to pick up where it left off."
	}
	// Only a chat says for sure that it's mid-turn. A tool in a terminal is closed as its tab always was.
	if e.chat == nil || !e.chat.busy {
		done()
		return
	}
	a.ask(e.Name+" is working, and closing stops it.", choice{'c', "Close", done}, choice{'k', "Keep open", func() {}})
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

// putRight draws text ending at maxX, if it fits after minX.
func (a *app) putRight(y, minX, maxX int, text string, style tcell.Style) {
	if x := maxX - runewidth.StringWidth(text); x >= minX {
		a.put(x, y, maxX, text, style)
	}
}

// drawSidebarFrame is Orchestrator's sidebar: its two tabs, Threads and Pipelines, the actions, the
// tab's rows, and at the foot the folder the threads start in and today's date.
func (a *app) drawSidebarFrame(r rect, style tcell.Style) {
	maxX := r.x + r.w
	a.sidebarTabs(r)
	a.fillBorder(rect{r.x, r.y + 1, r.w, 1}, style)
	list := rect{r.x + 1, r.y + 1, r.w - 2, r.h - 1}
	if r.h >= 8 { // The actions, over the rows.
		y := r.y + 2
		buttons := []headerButton{{"✚ New", "", a.th.accent, a.openSessionPicker}}
		if a.sessions.tab == tabPipelines {
			buttons[0] = headerButton{either(r.w >= 30, "✚ New pipeline", "✚ Pipeline"), "", a.th.icon["cyan"], a.newPipeline}
		}
		if a.sessions.cur != nil || a.pipeOn() {
			buttons = append(buttons, headerButton{"× Close", "", a.th.muted, func() { a.doInAIMode("tab.close") }})
		}
		buttons = append(buttons, headerButton{"▤ Usage", "▤", a.th.icon["purple"], a.toggleUsage})
		x := r.x + 2
		for _, b := range buttons {
			label := b.label
			if w := runewidth.StringWidth(label); x+w > maxX-1 && b.short != "" {
				label = b.short // Just the icon, where the name doesn't fit.
			}
			w := runewidth.StringWidth(label)
			if x+w > maxX-1 {
				break
			}
			a.put(x, y, x+w, label, b.style.Bold(true))
			a.hits = append(a.hits, hit{area: rect{x - 1, y, w + 2, 1}, click: func(int, int, tcell.ModMask) { b.run() }})
			x += w + 3
		}
		list.y, list.h = y, list.h-(y-r.y-1)
	}
	if r.h >= 12 { // The foot: a rule, the folder, the date.
		foot := r.y + r.h - 2
		list.h -= 3
		a.fillBorder(rect{r.x, foot - 1, r.w, 1}, style)
		a.put(r.x+1, foot, maxX-1, "⌂ "+project.Collapse(a.dirPath()), a.th.muted)
		now := time.Now()
		x := a.put(r.x+1, foot+1, maxX-1, "◷ "+now.Format("Mon 2 Jan 2006"), a.th.muted)
		a.putRight(foot+1, x+1, maxX-1, now.Format("15:04"), a.th.primary)
	}
	a.drawSessions(list)
}
