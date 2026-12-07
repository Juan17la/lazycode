package app

import (
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/Juan17la/lazycode/internal/buffer"
	"github.com/Juan17la/lazycode/internal/session"
	"github.com/Juan17la/lazycode/internal/term"
	"github.com/gdamore/tcell/v2"
	"github.com/mattn/go-runewidth"
)

const (
	// activeOutput is how recent output must be for a tab's marker to show it as active.
	activeOutput = 1500 * time.Millisecond
	// quietPeriod is how long after working a tool must be silent to count as finished (doc 10).
	quietPeriod = 5 * time.Second
	// resizeNoise is how long a resized tool's redrawing isn't taken for work.
	resizeNoise = 2 * time.Second
	// sleepSample is how far apart CPU use is measured before a session can sleep.
	sleepSample = time.Minute
	// failedResume is how soon an exit counts as a resume that didn't work.
	failedResume = 5 * time.Second
)

// sessionEntry is one line in the AI sessions view: an AI session, or a plain shell (Q-60).
type sessionEntry struct {
	session.Session
	isShell     bool
	tab         *tabItem  // Nil while it's sleeping, or shown as a chat.
	chat        *chat     // A native thread's, while it runs (O3).
	lean        []string  // A pipeline agent's arguments that keep its context small, if any.
	drawer      *term.Tab // The thread's terminal, in a drawer (O5).
	drawerOn    bool
	drawerW     int
	drawerH     int
	status      session.Status
	resumedAt   time.Time
	seenOutput  time.Time // Output up to here has been looked at, or reported.
	seenBells   int64
	ignoreUntil time.Time
	cpu         time.Duration // The last CPU sample, for sleeping.
	cpuAt       time.Time     // When it was taken, or zero if there's none.
	// Learning the tool's own session ID (learnid.go): since when, when to try next, and the output last tried for.
	learnFrom, learnAt, learnSeen time.Time
	learnGap                      time.Duration
}

// sessionList is the AI sessions view's state. The tests replace its functions, so that they don't
// show real notifications or wait for real CPU use.
type sessionList struct {
	entries  []*sessionEntry
	sel      int // A row of aiRows.
	tab      int // The sidebar's tab, Threads or Pipelines, and where each had its selection.
	tabSel   [2]int
	paused   []pausedPipe // The paused pipelines saved, as last read.
	pausedAt time.Time
	folded   map[string]bool // Folded groups in the tree, by row key.
	cur      *sessionEntry   // The one AI mode shows, and comes back to.
	path     string
	// History (O2): past sessions, and the one shown read only in the main area instead of cur.
	history     []session.Past
	histReading bool
	histRead    bool
	past        *session.Past
	pastChat    *chat // past's turns, laid out as a chat.
	scroll      int
	inDrawer    bool      // The shown thread's drawer has the keys, not its chat or tool.
	place       orchPlace // What Orchestrator showed when it was left (aimode.go).
	learning    bool      // A tool is being asked for its session IDs.
	send        func(title, body string)
	cpuOf       func(pid int) (time.Duration, error)
}

func (a *app) loadSessions() {
	s := &a.sessions
	path, err := session.StatePath()
	if err != nil {
		return // Nothing is saved between runs, and the rest still works.
	}
	s.path = path
	saved, err := session.Load(path)
	if err != nil {
		a.message = err.Error() // Losing this only loses the list (doc 08).
	}
	for _, one := range saved {
		if strings.HasPrefix(one.Name, "Pipeline ") && one.Approve == permCustom && one.Pipeline == "" {
			one.Pipeline, one.PipeTitle = "old", "Earlier pipelines" // Agents saved before they were tagged.
		}
		s.entries = append(s.entries, &sessionEntry{Session: one})
	}
}

func (a *app) saveSessions() {
	s := &a.sessions
	if s.path == "" {
		return
	}
	saved := []session.Session{}
	for _, e := range s.entries {
		if !e.isShell { // A shell can't come back, so it isn't kept.
			saved = append(saved, e.Session)
		}
	}
	if err := session.Save(s.path, saved); err != nil {
		a.message = "Sessions weren't saved: " + err.Error()
	}
}

func (a *app) harness(name string) (session.Harness, bool) {
	all := a.allTools()
	i := slices.IndexFunc(all, func(h session.Harness) bool { return h.Name == name })
	if i < 0 {
		return session.Harness{}, false
	}
	return all[i], true
}

// aiRow is one line of the AI tree: a project, a folder, or a session (with e set).
type aiRow struct {
	key    string // Folds the group: "p:" and the project's name, or "d:" and the folder.
	label  string
	depth  int
	e      *sessionEntry
	past   *session.Past // A History row.
	change *changedFile  // A Changes row (O4).
	todo   *todo         // A Todo row.
	pipe   *pipeRef      // A row of the current pipeline, in the Pipelines tab.
	paused *pausedPipe   // A paused pipeline saved for another folder.
}

// threadRowsAll is the Threads tab's tree: every project's sessions, not shells, which stay in Code, under the folder each tool was opened in, newest
// first. Hidden ones stay saved, but aren't shown. A folder in no project goes under Other folders.
func (a *app) threadRowsAll() []aiRow {
	type group struct {
		name string
		dirs []string
		of   map[string][]*sessionEntry
	}
	var groups []*group
	placed := map[*sessionEntry]bool{}
	for _, p := range a.projects {
		g := &group{name: p.Name, of: map[string][]*sessionEntry{}}
		for _, dir := range p.Dirs {
			for _, e := range a.sessions.entries {
				if e.listed() && !placed[e] && inDir(dir, e.home()) {
					placed[e] = true
					g.of[dir] = append(g.of[dir], e)
				}
			}
			if len(g.of[dir]) > 0 {
				g.dirs = append(g.dirs, dir)
			}
		}
		groups = append(groups, g)
	}
	other := &group{name: "Other folders", of: map[string][]*sessionEntry{}}
	for _, e := range a.sessions.entries {
		if e.listed() && !placed[e] {
			if len(other.of[e.home()]) == 0 {
				other.dirs = append(other.dirs, e.home())
			}
			other.of[e.home()] = append(other.of[e.home()], e)
		}
	}
	groups = append(groups, other)

	var rows []aiRow
	for _, g := range groups {
		if len(g.dirs) == 0 {
			continue
		}
		key := "p:" + g.name
		rows = append(rows, aiRow{key: key, label: g.name})
		if a.sessions.folded[key] {
			continue
		}
		for _, dir := range g.dirs {
			list := g.of[dir]
			slices.SortStableFunc(list, func(l, r *sessionEntry) int {
				if l.Pinned != r.Pinned {
					return pick(l.Pinned, -1, 1) // Pinned first.
				}
				return r.Created.Compare(l.Created)
			})
			depth := 1
			if len(g.dirs) > 1 { // One folder needs no heading of its own.
				key := "d:" + dir
				rows = append(rows, aiRow{key: key, label: filepath.Base(dir), depth: 1})
				if a.sessions.folded[key] {
					continue
				}
				depth = 2
			}
			for _, e := range list {
				rows = append(rows, aiRow{label: e.Name, depth: depth, e: e})
			}
		}
	}
	rows = append(rows, a.threadRows()...)
	return append(rows, a.historyRows()...)
}

// selected returns the tree's selected row, keeping the selection on a row.
func (a *app) selected(rows []aiRow) (aiRow, bool) {
	s := &a.sessions
	s.sel = max(0, min(s.sel, len(rows)-1))
	if len(rows) == 0 {
		return aiRow{}, false
	}
	return rows[s.sel], true
}

// selectEntry moves the tree's selection to a session, unfolding the tree if it's folded away.
func (a *app) selectEntry(e *sessionEntry) {
	a.pickTab(e)
	for range 2 {
		if i := slices.IndexFunc(a.aiRows(), func(r aiRow) bool { return r.e == e }); i >= 0 {
			a.sessions.sel = i
			return
		}
		maps.DeleteFunc(a.sessions.folded, func(key string, _ bool) bool { return !strings.HasPrefix(key, historyKey) })
	}
}

// selectASession moves the tree's selection off a heading, to the shown session or else the first.
func (a *app) selectASession() {
	rows := a.aiRows()
	if row, ok := a.selected(rows); !ok || row.e != nil || a.sessions.tab != tabThreads {
		return
	}
	if e := a.sessions.cur; e != nil && slices.ContainsFunc(rows, func(r aiRow) bool { return r.e == e }) {
		a.selectEntry(e)
		return
	}
	if i := slices.IndexFunc(rows, func(r aiRow) bool { return r.e != nil }); i >= 0 {
		a.sessions.sel = i
	}
}

// inProject returns this project's entries that are hidden, or that aren't.
func (a *app) inProject(hidden bool) []*sessionEntry {
	var out []*sessionEntry
	for _, e := range a.sessions.entries {
		if e.Hidden == hidden && slices.ContainsFunc(a.projects[a.project].Dirs, func(dir string) bool { return inDir(dir, e.home()) }) {
			out = append(out, e)
		}
	}
	return out
}

// Starting.

// openTerminal starts a command in a new tab in the dock, under the code.
func (a *app) openTerminal(dir string, args []string) (*tabItem, error) {
	st := a.dir()
	_, _, tabs := a.regions()
	_, _, dock := a.dockArea(st, tabs)
	it, err := a.startIn(st, st.dock, dir, args, (&pane{area: dock}).content())
	if err == nil {
		a.dockHidden = false
	}
	return it, err
}

// openAITab starts an AI tool in Orchestrator, in the area its chat takes under the title.
func (a *app) openAITab(dir string, args []string) (*tabItem, error) {
	a.enterOrchestrator()
	_, _, main := a.regions()
	return a.startIn(a.dir(), a.dir().ai, dir, args, rect{main.x, main.y + 2, main.w, max(1, main.h-2)})
}

// startIn runs a command in a new tab at the end of p, and focuses it.
func (a *app) startIn(st *dirState, p *pane, dir string, args []string, size rect) (*tabItem, error) {
	t, err := term.Start(dir, args, size.w, size.h, a.requestRedraw)
	if err != nil {
		return nil, err
	}
	t.SetScrollback(a.cfg.Terminal.Scrollback)
	it := &tabItem{term: t, w: size.w, h: size.h}
	p.tabs = append(p.tabs, it)
	p.cur = len(p.tabs) - 1
	a.focusPane(st, p)
	a.tabFocused = true
	return it, nil
}

// focusPane gives a pane the keys, remembering Code's own focus when Orchestrator takes it.
func (a *app) focusPane(st *dirState, p *pane) {
	if p == st.ai && st.focus != st.ai {
		st.codeFocus = st.focus
	}
	st.focus = p
}

// addShellEntry lists a plain terminal tab (FR-5.12).
func (a *app) addShellEntry(it *tabItem) {
	e := &sessionEntry{isShell: true, tab: it, status: session.Running}
	e.Name, e.Dir = it.name(), a.dirPath()
	e.Created, e.Used = time.Now(), time.Now()
	it.sess = e
	a.sessions.entries = append(a.sessions.entries, e)
	a.sessions.cur = e
}

// sessionCommand is :session, or :session hidden to bring back what Delete took off the list.
func (a *app) sessionCommand(args []string) {
	if len(args) == 1 && args[0] == "hidden" {
		a.openHiddenPicker()
		return
	}
	a.openSessionPicker()
}

// openHiddenPicker lists this project's hidden sessions. Picking one puts it back on the list, still
// asleep or still running, exactly as it was (FR-5.11).
func (a *app) openHiddenPicker() {
	hidden := a.inProject(true)
	if len(hidden) == 0 {
		a.message = "No hidden sessions in this project."
		return
	}
	s := &switcher{title: "Bring back a session"}
	for _, e := range hidden {
		s.labels = append(s.labels, e.Name+"  ("+e.Harness+")")
	}
	s.pick = func(i int) {
		hidden[i].Hidden = false
		a.saveSessions()
		a.message = hidden[i].Name + " is back on the list."
	}
	a.switcher = s
}

// allTools are every AI tool LazyCode knows, the built-in ones and the config's, each with its command
// found on this machine: on the PATH, or where installers put them when the PATH doesn't say.
func (a *app) allTools() []session.Harness {
	all := session.Merge(a.cfg.Harness)
	for i := range all {
		if path := findTool(all[i].Command); path != "" {
			all[i].Command = path
		}
	}
	return all
}

// tools are the AI tools to offer: only the ones installed on this machine.
func (a *app) tools() []session.Harness {
	return slices.DeleteFunc(a.allTools(), func(h session.Harness) bool {
		_, err := exec.LookPath(h.Command)
		return err != nil
	})
}

// toolDirs are where AI tools' installers put them, for a PATH that doesn't have them, such as when
// LazyCode is started from a desktop launcher rather than a shell.
func toolDirs() []string {
	home, _ := os.UserHomeDir() //nolint:errcheck // No home, only the system's folders.
	dirs := []string{"/usr/local/bin", "/opt/homebrew/bin", "/home/linuxbrew/.linuxbrew/bin"}
	if home != "" {
		for _, d := range []string{".local/bin", ".claude/local", ".opencode/bin", ".bun/bin", ".npm-global/bin", ".npm/bin", ".yarn/bin",
			".volta/bin", ".deno/bin", ".cargo/bin", "go/bin", ".amp/bin", ".goose/bin", "bin", "AppData/Roaming/npm"} {
			dirs = append(dirs, filepath.Join(home, d))
		}
		nvm, _ := filepath.Glob(filepath.Join(home, ".nvm", "versions", "node", "*", "bin")) //nolint:errcheck // A bad pattern can't happen.
		dirs = append(dirs, nvm...)
	}
	return dirs
}

// findTool is the full path of a command: from the PATH, or one of toolDirs. "" when it isn't installed.
func findTool(command string) string {
	if command == "" {
		return ""
	}
	if path, err := exec.LookPath(command); err == nil {
		return path
	}
	if strings.ContainsRune(command, filepath.Separator) {
		return ""
	}
	names := []string{command}
	if runtime.GOOS == "windows" {
		names = append(names, command+".exe", command+".cmd")
	}
	for _, dir := range toolDirs() {
		for _, name := range names {
			path := filepath.Join(dir, name)
			if info, err := os.Stat(path); err == nil && !info.IsDir() && (runtime.GOOS == "windows" || info.Mode()&0o111 != 0) {
				return path
			}
		}
	}
	return ""
}

// openSessionPicker asks which tool to start (doc 10).
func (a *app) openSessionPicker() {
	tools := a.tools()
	if len(tools) == 0 {
		a.message = "No AI tools found on this machine: install Claude Code, Codex, OpenCode or Gemini CLI, or add one in the config."
		return
	}
	s := &switcher{title: "Start a session"}
	for _, h := range tools {
		s.labels = append(s.labels, h.Name)
	}
	s.pick = func(i int) { a.startSession(tools[i]) }
	a.switcher = s
}

// startSession runs a new session of a tool in the active directory.
func (a *app) startSession(h session.Harness) { a.startSessionIn(h, a.dirPath(), "", "") }

func (a *app) nextName(tool string) string {
	for n := 1; ; n++ {
		name := fmt.Sprintf("%s %d", tool, n)
		if !slices.ContainsFunc(a.sessions.entries, func(e *sessionEntry) bool { return e.Name == name }) {
			return name
		}
	}
}

// startThread runs a new thread: as a chat for a pipeline's agent, or else in the tool's screen.
func (a *app) startThread(e *sessionEntry, h session.Harness) bool {
	if a.native(e) {
		if _, err := exec.LookPath(h.Command); err != nil {
			a.message = h.Name + " isn't installed: can't find " + h.Command
			return false
		}
		return a.startChat(e, h, "")
	}
	return a.launch(e, h, h.ArgsTool(e.ID, e.toolID(h), false), false)
}

// launch runs the tool with args and gives the entry its tab. It reports whether that worked.
func (a *app) launch(e *sessionEntry, h session.Harness, args []string, resume bool) bool {
	if _, err := exec.LookPath(h.Command); err != nil {
		a.message = h.Name + " isn't installed: can't find " + h.Command
		return false
	}
	if _, err := os.Stat(e.Dir); err != nil {
		a.message = e.Name + "'s folder is missing: " + e.Dir // Q-66: the entry stays.
		return false
	}
	it, err := a.openAITab(e.Dir, args)
	if err != nil {
		a.message = err.Error()
		return false
	}
	it.term.Name = e.Name
	it.sess = e
	e.tab, e.status = it, session.Running
	e.Used = time.Now()
	a.sessions.cur, a.sessions.past = e, nil
	e.seenOutput, e.seenBells, e.cpuAt = time.Now(), 0, time.Time{}
	e.resumedAt = time.Time{}
	if resume {
		e.resumedAt = time.Now()
	}
	a.beginLearn(e, h)
	return true
}

// openEntry goes to a session, resuming it if it's asleep (FR-5.8). Another directory's session
// switches there first (doc 10).
func (a *app) openEntry(e *sessionEntry) {
	a.enterOrchestrator()
	if e.Pipeline == "" {
		a.setTab(tabThreads)
	}
	if !inDir(a.dirPath(), e.home()) {
		a.moveToPath(e.home())
	}
	if e.chat != nil {
		e.Used, a.sessions.cur, a.sessions.past = time.Now(), e, nil
		a.tabFocused = true
		a.saveSessions()
		return
	}
	if e.tab != nil {
		st, p := a.findTab(e.tab)
		if st != nil {
			a.focusPane(st, p)
			p.cur = slices.Index(p.tabs, e.tab)
			a.tabFocused = true
		}
		e.Used, a.sessions.cur, a.sessions.past = time.Now(), e, nil
		a.saveSessions()
		return
	}
	h, ok := a.harness(e.Harness)
	if !ok {
		a.message = e.Harness + " isn't in the tool list any more, so " + e.Name + " can't start."
		return
	}
	if a.native(e) {
		if _, err := exec.LookPath(h.Command); err != nil {
			a.message = h.Name + " isn't installed: can't find " + h.Command
			return
		}
		a.startChat(e, h, "")
		a.saveSessions()
		return
	}
	resume := e.resumes(h) // Without resume fields, or a session the tool never saved, it starts afresh (Q-59).
	a.launch(e, h, h.ArgsTool(e.ID, e.toolID(h), resume), resume)
}

func (a *app) findTab(it *tabItem) (*dirState, *pane) {
	for _, st := range a.dirs {
		for _, p := range st.panes() {
			if slices.Contains(p.tabs, it) {
				return st, p
			}
		}
	}
	return nil, nil
}

// tabClosed runs as any tab closes. A closed AI session can come back. A shell can't.
func (a *app) tabClosed(it *tabItem) {
	e := it.sess
	if e == nil {
		return
	}
	if e.isShell {
		s := &a.sessions
		s.entries = slices.DeleteFunc(s.entries, func(other *sessionEntry) bool { return other == e })
		return
	}
	e.tab, e.status = nil, session.Sleeping
	a.saveSessions()
}

// The view's keys.

func (a *app) doInSessionsView(action string) bool {
	rows := a.aiRows()
	s := &a.sessions
	row, ok := a.selected(rows)
	if s.tab == tabPipelines && a.doInPipelines(action, rows, row, ok) {
		return true
	}
	switch action {
	case "sidebar.tab":
		a.setTab(1 - s.tab)
	case "session.show":
		a.toggleShown(row, ok)
	case "tree.up":
		s.sel = max(0, s.sel-1)
	case "tree.down":
		s.sel = max(0, min(s.sel+1, len(rows)-1))
	case "tree.select":
		switch {
		case !ok:
		case row.past != nil && s.past == row.past: // Read, then Enter again resumes it.
			a.openEntry(a.adopt(row.past))
		case row.past != nil:
			a.showPast(row.past)
		case row.e != nil:
			a.openEntry(row.e)
		case row.change != nil:
			a.openDiff(row.change)
		case row.todo != nil:
		default:
			a.fold(row.key, !a.isFolded(row.key))
		}
	case "tree.open":
		if ok && row.e == nil {
			a.fold(row.key, false)
		}
	case "tree.close": // On a session, it goes up to its group.
		if ok && row.e == nil {
			a.fold(row.key, true)
		}
		for i := s.sel - 1; ok && row.e != nil && i >= 0; i-- {
			if rows[i].depth < row.depth {
				s.sel = i
				break
			}
		}
	case "tree.refresh": // Reads History again. F2 renames.
		a.loadHistory(true)
	case "session.hide":
		if ok && (row.e != nil || row.past != nil) {
			a.hideEntry(a.entryOf(row))
		}
	case "session.fork":
		if ok {
			a.forkRow(row)
		}
	case "session.pin":
		if ok && (row.e != nil || row.past != nil) {
			a.pinRow(row)
		}
	case "panel.search":
		a.searchThreads()
	case "session.worktree":
		a.chooseWorktreeTool()
	case "move.page_up", "move.page_down":
		s.scroll += pick(action == "move.page_up", -1, 1) * 20
	default:
		return false
	}
	return true
}

func (a *app) fold(key string, folded bool) {
	if a.sessions.folded == nil {
		a.sessions.folded = map[string]bool{}
	}
	a.sessions.folded[key] = folded
}

// renameInPanel is F2 in a side panel: rename the selected file or folder in Files, or the selected
// session in AI. It reports whether this view had something to rename.
func (a *app) renameInPanel() bool {
	switch a.focusedView() {
	case viewFiles:
		t := a.tree()
		if t.Sel < 0 || t.Sel >= len(t.Rows) {
			return false
		}
		path := t.Rows[t.Sel].Path
		if slices.Contains(a.projects[a.project].Dirs, path) {
			a.message = "Take this folder out of the project with :dir remove."
			return true
		}
		a.openRename(path)
		return true
	case viewAI:
		row, ok := a.selected(a.aiRows())
		if !ok || (row.e == nil && row.past == nil) {
			return true
		}
		e := a.entryOf(row)
		a.ask1Line("Rename to:", e.Name, func(name string) {
			e.Name = name
			if e.tab != nil && e.tab.term != nil {
				e.tab.term.Name = name
			}
			a.saveSessions()
		})
		return true
	}
	return false
}

// hideEntry removes an entry from the list for good, stopping it if it's running. One from History is
// archived instead, so it doesn't come back there. It never touches a tool's own data (Q-60), so the
// chat is still in the tool.
func (a *app) hideEntry(e *sessionEntry) {
	s := &a.sessions
	if a.inRunningPipe(e) {
		a.message = e.Name + " is working for the running pipeline: stop it first (x on its page)."
		return
	}
	a.pipeForget(e)
	if e.Past {
		e.Hidden = true
	} else {
		s.entries = slices.DeleteFunc(s.entries, func(other *sessionEntry) bool { return other == e })
	}
	if s.cur == e {
		s.cur = nil
	}
	e.stopChat()
	e.closeDrawer()
	if e.tab != nil {
		if st, p := a.findTab(e.tab); st != nil {
			a.removeTab(st, p, e.tab)
		}
	}
	a.saveSessions()
	a.message = e.Name + " is deleted from the list. The tool still has its chat."
}

// Drawing.

func (e *sessionEntry) marker() string {
	switch e.status {
	case session.Running:
		if e.isShell {
			return "❯"
		}
		return "✻"
	case session.Attention:
		return "●"
	case session.Exited:
		return "✗"
	}
	return "○"
}

func (a *app) drawSessions(r rect) {
	maxX := r.x + r.w
	y0, rows := r.y+1, r.h-1
	list := a.aiRows()
	s := &a.sessions
	a.selected(list)
	if len(list) == 0 {
		a.drawEmptySidebar(r.x+1, y0, maxX)
		return
	}
	if a.drawAgentHint(r.x+1, y0+rows-1, maxX, list) { // A line for the agent selected, so it isn't one in the list.
		rows--
	}
	top := max(0, s.sel-rows+1)
	focused := !a.tabFocused && a.focusedView() == viewAI
	// First, because the last hit under the mouse wins, and each row's × is added after.
	a.hits = append(a.hits, hit{
		area: rect{r.x, y0, r.w, rows},
		click: func(_, y int, _ tcell.ModMask) {
			if i := top + y - y0; i >= 0 && i < len(list) {
				s.sel = i
				a.doInSessionsView("tree.select")
			}
		},
		wheel: func(delta int) { s.sel = max(0, min(s.sel+delta, len(list)-1)) },
	})
	now := time.Now()
	for i := top; i < len(list) && i < top+rows; i++ {
		row := list[i]
		y := y0 + i - top
		x := r.x + 1 + 2*row.depth
		sel := i == s.sel && focused
		if sel { // The whole row, so the selection reads as one band.
			for cx := r.x; cx < maxX; cx++ {
				a.screen.SetContent(cx, y, ' ', nil, a.th.active)
			}
		}
		if row.change != nil || row.todo != nil {
			a.drawThreadRow(row, x, y, maxX, sel)
			continue
		}
		if row.pipe != nil || row.paused != nil {
			a.drawPipeRow(row, x, y, maxX, sel)
			continue
		}
		if p := row.past; p != nil { // Its title, and where it ran: the period's heading says when.
			where := "" // The title comes first: the folder only shows in a wide sidebar.
			if maxX-x >= 44 {
				where = runewidth.Truncate(filepath.Base(p.Dir), 14, "…")
			}
			end := maxX - runewidth.StringWidth(where) - 1
			a.put(end, y, maxX, where, pick(sel, a.th.active, a.th.muted))
			a.put(x, y, end-1, runewidth.Truncate(p.Title, end-1-x, "…"), pick(sel, a.th.active, pick(s.past == p, a.th.primary.Bold(true), a.th.primary)))
			continue
		}
		if row.e == nil { // A heading: a project, a folder, or one of the sections under the threads.
			style := a.th.muted
			switch {
			case strings.HasPrefix(row.key, "p:"):
				style = a.th.primary.Bold(true)
			case row.key == changesKey:
				style = a.th.icon["yellow"].Bold(true)
			case row.key == todoKey:
				style = a.th.icon["cyan"].Bold(true)
			case row.key == historyKey:
				style = a.th.icon["purple"].Bold(true)
			case strings.HasPrefix(row.key, historyKey): // A period of History.
				style = a.th.muted.Italic(true)
			}
			a.put(x, y, maxX, either(a.isFolded(row.key), "▸ ", "▾ ")+row.label, pick(sel, a.th.active.Bold(true), style))
			continue
		}
		e := row.e
		markStyle := map[session.Status]tcell.Style{session.Running: a.th.accent, session.Attention: a.th.success, session.Exited: a.th.err}[e.status]
		if markStyle == (tcell.Style{}) {
			markStyle = a.th.muted
		}
		name := pick(e.status == session.Attention, a.th.success, a.th.primary)
		if e == s.cur {
			name = name.Bold(true)
		}
		age := when(e.Created, now)
		if e.Pinned {
			age = "⚲ " + age
		}
		end := maxX - 3 - runewidth.StringWidth(age)
		a.put(end, y, maxX-3, age, pick(sel, a.th.active, a.th.muted))
		x = a.put(x, y, end-1, e.marker()+" ", pick(sel, a.th.active, markStyle))
		a.put(x, y, end-1, runewidth.Truncate(e.Name, end-1-x, "…"), pick(sel, a.th.active, name))
		a.put(maxX-3, y, maxX, " × ", pick(sel, a.th.active.Foreground(accentOf(a.th)), a.th.muted))
		a.hits = append(a.hits, hit{area: rect{maxX - 3, y, 3, 1}, click: func(int, int, tcell.ModMask) { a.hideEntry(e) }})
	}
}

// Time.

// isViewing reports whether the user is in this tab now. Notifications skip it (doc 10).
func (a *app) isViewing(it *tabItem) bool { return a.page == nil && a.tabFocused && a.tab() == it }

// isVisible reports whether a tab is on screen, even if another has focus.
func (a *app) isVisible(it *tabItem) bool {
	if a.aiMode {
		return a.sessions.cur != nil && a.sessions.cur.tab == it
	}
	return slices.ContainsFunc(a.shownPanes(a.dir()), func(p *pane) bool { return p.current() == it })
}

// housekeeping runs once a second, keeping each session's status up to date (doc 10). Detection is
// approximate (Q-72): a bell, or a stretch of output followed by quiet.
func (a *app) housekeeping(now time.Time) {
	for _, e := range slices.Clone(a.sessions.entries) {
		if e.chat != nil {
			a.maybePark(e, now)
		}
		if e.tab == nil || e.tab.term == nil {
			continue
		}
		a.updateEntry(e, now)
		if e.tab != nil && !e.isShell {
			a.learnToolID(e, now)
			a.maybeSleep(e, now)
		}
	}
}

func (a *app) updateEntry(e *sessionEntry, now time.Time) {
	t := e.tab.term
	viewing := a.isViewing(e.tab)
	if done, code := t.Exited(); done {
		if e.status != session.Exited {
			e.status = session.Exited
			if !e.isShell && !e.resumedAt.IsZero() && code != 0 && now.Sub(e.resumedAt) < failedResume {
				a.message = e.Name + " didn't resume. Its tab shows why, and n starts a new session."
			} else if !e.isShell && !viewing {
				a.sessions.send(e.Name, "Finished")
			}
		}
		return
	}
	if viewing || e.isShell {
		if e.status == session.Attention {
			e.status = session.Running
		}
		e.seenOutput, e.seenBells = now, t.Bells()
		return
	}
	output := t.LastOutput()
	fresh := output.After(e.seenOutput) && output.After(e.ignoreUntil)
	if e.status == session.Attention && fresh {
		e.status = session.Running // It's working again.
	}
	bell := t.Bells() > e.seenBells
	if bell || (fresh && now.Sub(output) >= quietPeriod) {
		e.status = session.Attention
		e.seenOutput, e.seenBells = now, t.Bells()
		a.sessions.send(e.Name, "Finished, or asking for something")
	}
}

// maybeSleep stops a session once Q-77's rules hold, measuring CPU use over a while first.
func (a *app) maybeSleep(e *sessionEntry, now time.Time) {
	h, ok := a.harness(e.Harness)
	after := time.Duration(a.cfg.Sessions.SleepAfterMinutes) * time.Minute
	check := session.SleepCheck{
		After:     after,
		SinceOut:  now.Sub(e.tab.term.LastOutput()),
		Focused:   a.isVisible(e.tab),
		CanResume: ok && e.resumes(h),
	}
	if done, _ := e.tab.term.Exited(); done {
		return
	}
	// Everything but CPU use has to hold before measuring it, which isn't free.
	check.SampleOK = true
	if !session.ShouldSleep(check) {
		e.cpuAt = time.Time{}
		return
	}
	if !e.cpuAt.IsZero() && now.Sub(e.cpuAt) < sleepSample {
		return
	}
	cpu, err := a.sessions.cpuOf(e.tab.term.Pid())
	if err != nil {
		e.cpuAt = time.Time{}
		return // Unknown means stay awake.
	}
	check.CPUSamples = [2]time.Duration{e.cpu, cpu}
	check.SampleOK = !e.cpuAt.IsZero()
	e.cpu, e.cpuAt = cpu, now
	if session.ShouldSleep(check) {
		a.sleepEntry(e)
	}
}

// sleepEntry stops the tool and frees its screen. Selecting it resumes the same chat.
func (a *app) sleepEntry(e *sessionEntry) {
	st, p := a.findTab(e.tab)
	if st != nil {
		a.removeTab(st, p, e.tab) // Through tabClosed, which marks it as sleeping.
	}
}

// Quitting.

// quitCommand warns if a session looks like it's still working (doc 10), then asks about files.
func (a *app) quitCommand() {
	working := 0
	for _, e := range a.sessions.entries {
		if e.chat != nil && e.chat.busy {
			working++
		}
		if !e.isShell && e.tab != nil && e.tab.term != nil {
			if done, _ := e.tab.term.Exited(); !done && time.Since(e.tab.term.LastOutput()) < quietPeriod {
				working++
			}
		}
	}
	running, _ := a.runs.count()
	if working == 0 && running == 0 {
		a.askQuit(map[*buffer.File]bool{})
		return
	}
	warning := fmt.Sprintf("%d session(s) look busy, and quitting stops them.", working)
	switch {
	case working == 0:
		warning = fmt.Sprintf("%d running, which quitting stops: %s.", running, a.runs.names(nil))
	case running > 0:
		warning = fmt.Sprintf("%d session(s) look busy and %d running, and quitting stops them: %s.", working, running, a.runs.names(nil))
	}
	a.ask(warning,
		choice{'q', "Quit", func() { a.askQuit(map[*buffer.File]bool{}) }},
		choice{'c', "Cancel", func() {}})
}
