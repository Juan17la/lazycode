// Package app is the UI loop. One goroutine owns all state here (P-01), and other
// goroutines only ask it to redraw or to run something.
package app

import (
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/Juan17la/lazycode/internal/agent"
	"github.com/Juan17la/lazycode/internal/buffer"
	"github.com/Juan17la/lazycode/internal/config"
	"github.com/Juan17la/lazycode/internal/editor"
	"github.com/Juan17la/lazycode/internal/keymap"
	"github.com/Juan17la/lazycode/internal/notify"
	"github.com/Juan17la/lazycode/internal/project"
	"github.com/Juan17la/lazycode/internal/run"
	"github.com/Juan17la/lazycode/internal/session"
	"github.com/Juan17la/lazycode/internal/store"
	"github.com/Juan17la/lazycode/internal/term"
	"github.com/Juan17la/lazycode/internal/tree"
	"github.com/Juan17la/lazycode/internal/update"
	"github.com/gdamore/tcell/v2"
)

const frame = time.Second / 60 // Terminal output redraws at most this often.

// dirState is what belongs to one directory: its tree and its tabs (D-30).
type dirState struct {
	tree  *tree.Tree
	root  *split // The arrangement of the code's panes.
	dock  *pane  // Terminal tabs, under the code.
	ai    *pane  // AI sessions' tabs, shown only in Orchestrator, one at a time.
	focus *pane  // The pane new tabs go in, and that keys go to. Can be the dock, or ai in Orchestrator.
	// codeFocus is where focus was in Code before Orchestrator took it, to put it back.
	codeFocus *pane
	top       int // First tree row on screen.
}

type app struct {
	trashDir string        // Made by the first delete.
	trashed  []trashedFile // Newest last.
	pipe     *pipeline     // The pipeline Orchestrator shows when no thread is open.
	page     page          // The page over the whole window, such as Run or Usage, if one's open.
	usage    *usageLog     // What the agents used, read from usage.json once needed.
	screen   tcell.Screen
	redraw   chan struct{}
	projects []project.Project
	project  int
	dirOf    []int // Active directory of each project.
	dirs     map[string]*dirState

	state     project.State
	statePath string        // Empty means nothing is saved between runs.
	showAll   bool          // The tree shows all of the project's directories (Q-41).
	combined  *tree.Tree    // That tree, when it's showing.
	watcher   *tree.Watcher // Nil if the OS wouldn't give one, and r still refreshes.
	watching  []string

	cfg            config.Config
	keys           *keymap.Map
	th             theme
	showSecond     bool           // The second panel is open (Q-18).
	panelOf        map[string]int // Which panel holds each view: 0 is the first, 1 the second.
	onTop          [2]string      // The view showing in each panel, if it holds several.
	focusPanel     int            // The panel with focus, when a tab hasn't got it.
	sessions       sessionList
	input          *inputBar
	box            *textBox    // A text box being written in, over everything.
	review         *review     // The change being looked over before it's applied.
	onboard        *onboarding // The first-run screen, while it's open.
	srch           searchState
	git            gitState
	playSaved      *run.Saved
	runs           *runPage // What Run started, and its page (runs.go).
	live           liveUpdates
	hl             highlighting
	lang           language
	marks          map[*buffer.File]*fileMarks
	gitMarks       gitBadges
	modals         []*modal    // Open windows, the last on top.
	menu           *openMenu   // The open menu.
	complete       *completion // Suggestions under the cursor.
	snippet        *snippetRun // A snippet whose placeholders Tab goes through.
	hint           *paramHint  // The parameters of the call the cursor is in.
	wordCache      map[*buffer.File]wordsAt
	hoverBox       *hoverBox
	hoverSeq       int
	caretX, caretY int // Where the focused file's cursor was drawn, if caretOn.
	caretOn        bool
	mouse          mouseState
	termSel        termSelection
	panelW         int    // A panel's width, once dragged. 0 is the default.
	dockH          int    // The dock's height, once dragged. 0 is the default.
	dockHidden     bool   // The dock is put away, and its tools keep running.
	floating       []rect // Boxes drawn over everything this frame, with their own background.
	lines          []rect // Border lines drawn this frame, which joinLines joins where they meet.
	plugins        pluginState
	storeApp       storeState

	tabFocused     bool
	aiMode         bool // Orchestrator (D-47): the whole window is for AI, in place of Code.
	picking        bool // Started from the app icon, and no folder chosen yet: only the start window shows.
	codeTabFocused bool // Whether a tab had the keys in Code, for coming back to it.
	chord          bool // Ctrl+K was pressed, and the next key finishes it.
	escaped        bool // Esc was pressed in a file, so : opens the command bar next.
	pasting        bool // Between the two bracketed paste events.
	paste          strings.Builder
	command        *string   // The : bar's text, when it's open.
	switcher       *switcher // The open switcher.
	prevProject    string    // Where Alt+P starts: the project before this one, by name.
	prevDir        string    // And Alt+D: the folder before this one in this project.
	find           *findBar  // The open find bar.
	prompts        []*prompt // Questions waiting for an answer. The first one is showing.
	message        string
	shownMsg       string
	messages       []string // What was said, for :messages.
	upd            updates
	quit           bool
	hits           []hit // What the mouse can click, from the last frame.
	deferred       []hit // Drawn early, but above what comes later: the panels' edges.

	recovery      *editor.Recovery
	autoSaves     map[*buffer.File]*time.Timer
	register      string      // The last text copied here, for when there's no clipboard tool.
	clipboardJobs chan func() // Run in order, off the UI goroutine.
	tasks         chan func() // Run on the UI goroutine, for other goroutines.
	done          chan struct{}
}

func newApp(screen tcell.Screen, projects []project.Project, dir, startup string) *app {
	all, p, d := project.Locate(projects, dir)
	a := &app{
		screen:   screen,
		redraw:   make(chan struct{}, 1),
		projects: all,
		project:  p,
		dirOf:    make([]int, len(all)),
		dirs:     map[string]*dirState{},
		panelOf:  map[string]int{},
		cfg:      config.Default(),
		keys:     keymap.Default(),
		message:  startup,
		upd:      newUpdates(),
		storeApp: storeState{client: store.New()},

		autoSaves:     map[*buffer.File]*time.Timer{},
		marks:         map[*buffer.File]*fileMarks{},
		clipboardJobs: make(chan func(), 16),
		tasks:         make(chan func()),
		done:          make(chan struct{}),
	}
	a.dirOf[p] = d
	a.setTheme(a.cfg.UI.Theme)
	a.playSaved = run.NewSaved(a.settingsPath("directories.toml"))
	a.runs = newRunPage()
	a.sessions.send = func(title, body string) { go notify.Send(title, body) } //nolint:errcheck // The green detail still shows.
	a.sessions.cpuOf = session.TreeCPU
	a.sessions.folded = map[string]bool{historyKey: true, periodKey(3): true, periodKey(4): true} // History starts folded, and its older periods.
	return a
}

// Run shows the UI until the user quits, with dir as the starting folder. startup
// is shown first if it's set, such as a config error.
// pick starts on the start window instead, which waits for a folder to be chosen: the app icon's way in.
func Run(screen tcell.Screen, projects []project.Project, dir, startup, version string, pick bool) error {
	return runApp(screen, projects, dir, startup, func(a *app) { a.upd.version, a.picking = version, pick })
}

// runApp is Run, with a chance to change the app before it starts. Tests use it to fake the updater.
func runApp(screen tcell.Screen, projects []project.Project, dir, startup string, tweak func(*app)) error {
	if err := screen.Init(); err != nil {
		return err
	}
	defer screen.Fini()
	screen.EnablePaste()
	// Clicks, the wheel and dragging. Shift+drag still reaches the terminal's own selection.
	screen.EnableMouse(tcell.MouseDragEvents)

	a := newApp(screen, projects, dir, startup)
	tweak(a)
	defer a.upd.cancel()
	defer a.closeAllTabs()
	a.loadSettings()
	defer a.closePlugins()
	a.loadPlugins()
	cleanOldTrash()
	update.CleanOld()                        // Whether or not this start checks for a new version.
	go a.checkForUpdate(a.cfg.Updates.Check) // Off the UI goroutine, so it never delays the first frame.
	a.loadState()
	a.loadSessions()
	defer a.saveSessions()
	defer a.pausePipelineOnQuit()        // Before the threads are saved, and the agents stop.
	a.pipe = a.loadPipeline(a.dirPath()) // A pipeline paused here last time shows in the sidebar.
	if a.pipe != nil {
		a.sessions.tab = tabPipelines
	}
	a.startLive()
	defer a.stopLive()
	defer a.emptyTrash()
	defer a.saveState() // Before the tabs close, or there'd be nothing to save.

	// If the folder can't be found, writes fail and report it through this message.
	recoveryDir, _ := editor.RecoveryDir()
	a.recovery = editor.NewRecovery(recoveryDir, func(path string, err error) {
		a.post(func() { a.message = "Your unsaved work isn't protected: " + err.Error() })
	})
	defer a.recovery.Wait() // Lets waiting recovery files finish when stopped by a signal.
	a.offerRecovery()
	a.firstQuestions()
	if a.picking {
		a.openStart()
	}

	// SIGHUP arrives when the terminal window is closed.
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer signal.Stop(stop)

	if w, err := tree.Watch(func() { a.post(func() { a.tree().Refresh() }) }); err != nil {
		a.message = "Folders won't update by themselves, and r refreshes them: " + err.Error()
	} else {
		a.watcher = w
		defer w.Close() //nolint:errcheck // The app is stopping.
	}

	events := make(chan tcell.Event)
	defer close(a.done)
	go screen.ChannelEvents(events, a.done)
	go func() {
		for {
			select {
			case job := <-a.clipboardJobs:
				job()
			case <-a.done:
				return
			}
		}
	}()

	a.syncWatcher()
	a.draw()
	drawn := time.Now()
	var tick <-chan time.Time
	second := time.NewTicker(time.Second) // Activity, attention and sleeping change with time.
	defer second.Stop()
	for !a.quit {
		select {
		case ev := <-events:
			// A click goes by what's on screen, so a frame still waiting has to come first.
			if _, mouse := ev.(*tcell.EventMouse); mouse && tick != nil {
				a.draw()
			}
			a.handle(ev)
			// A paste is one key event per character. A key after a pause still draws at once.
			if _, key := ev.(*tcell.EventKey); key && time.Since(drawn) < frame {
				if tick == nil {
					tick = time.After(frame)
				}
				continue
			}
		case task := <-a.tasks:
			task()
			// Agents send a task for each bit of text they write: several at once would draw the whole
			// screen hundreds of times a second. A frame at most, as for terminal output.
			if time.Since(drawn) < frame {
				if tick == nil {
					tick = time.After(frame)
				}
				continue
			}
		case now := <-second.C:
			a.housekeeping(now)
			a.gitTick(now)
			a.showUpdateNote()
		case <-a.redraw:
			if tick == nil {
				tick = time.After(frame)
			}
			continue
		case <-tick:
			tick = nil
		case <-stop:
			return nil
		}
		a.leaveFinishedTab()
		a.syncWatcher()
		a.syncLive()
		a.syncHighlight()
		a.syncServers()
		a.syncEdited()
		a.draw()
		drawn = time.Now()
	}
	return nil
}

func (a *app) requestRedraw() {
	select {
	case a.redraw <- struct{}{}:
	default: // One is already waiting.
	}
}

// post runs f on the UI goroutine.
func (a *app) post(f func()) {
	select {
	case a.tasks <- f:
	case <-a.done:
	}
}

// leaveFinishedTab gives the keys back when a focused terminal tab's command ends.
// Otherwise they'd keep going to a tool that's gone, and : would seem to do nothing.
func (a *app) leaveFinishedTab() {
	if !a.tabFocused || a.curChat() != nil || a.pipeOn() { // A chat has no tab, and keeps the keys.
		return
	}
	it := a.tab()
	if it == nil {
		a.tabFocused = false
		return
	}
	if it.term != nil {
		if done, code := it.term.Exited(); done {
			a.tabFocused = false
			a.message = fmt.Sprintf("%s exited with code %d. Ctrl+W closes its tab.", it.name(), code)
		}
	}
}

func (a *app) dirPath() string { return a.projects[a.project].Dirs[a.dirOf[a.project]] }

func (a *app) dir() *dirState {
	path := a.dirPath()
	st := a.dirs[path]
	if st == nil {
		st = a.newDirState(path)
		a.dirs[path] = st
	}
	return st
}

// tab returns the focused pane's current tab, if it has one.
func (a *app) tab() *tabItem { return a.dir().focus.current() }

func (a *app) closeAllTabs() {
	for _, e := range a.sessions.entries {
		e.stopChat()
		e.closeDrawer()
	}
	a.stopRuns()
	var wg sync.WaitGroup
	for _, st := range a.dirs {
		for _, p := range st.panes() {
			for _, it := range p.tabs {
				if it.term != nil {
					wg.Go(it.term.Close)
				} else {
					// Windows won't let anything delete a file while it's mapped.
					it.ed.File.Close() //nolint:errcheck // Only frees memory, and the app is stopping.
				}
			}
		}
	}
	wg.Wait()
	a.stopHighlight()
	a.stopAllServers()
}

// Settings.

func (a *app) settingsPath(name string) string {
	dir, err := config.Dir()
	if err != nil {
		return name
	}
	return filepath.Join(dir, name)
}

// loadSettings reads the config files. A broken config.toml keeps the settings in use,
// and keys.toml applies whatever it can (doc 07).
func (a *app) loadSettings() {
	var problems []string
	cfg, err := config.Load(a.settingsPath("config.toml"))
	if err != nil {
		problems = append(problems, err.Error())
	} else {
		a.cfg = cfg
	}
	keys, err := keymap.Load(a.settingsPath("keys.toml"))
	if err != nil {
		problems = append(problems, err.Error())
	}
	a.keys = keys
	a.setTheme(a.cfg.UI.Theme)
	switch mb := a.cfg.Sessions.AgentMemoryMB; {
	case mb < 0:
		agent.MemoryMax = 0
	case mb == 0:
		agent.MemoryMax = agent.AutoMemoryMax()
	default:
		agent.MemoryMax = int64(mb) << 20
	}
	for _, st := range a.dirs {
		for _, p := range st.panes() {
			for _, it := range p.tabs {
				if it.ed != nil {
					it.ed.TabSize = a.cfg.Editor.TabSize
				}
			}
		}
	}
	if len(problems) > 0 {
		a.message = strings.Join(append(problems, a.message), "  ")
	}
}

// Input.

func (a *app) handle(ev tcell.Event) {
	switch ev := ev.(type) {
	case *tcell.EventResize:
		a.screen.Sync()
	case *tcell.EventMouse:
		a.handleMouse(ev)
	case *tcell.EventPaste:
		a.pasting = ev.Start()
		if ev.End() {
			a.finishPaste(a.paste.String())
			a.paste.Reset()
		}
	case *tcell.EventKey:
		switch {
		case a.pasting:
			a.addPaste(ev)
		default:
			a.handleKey(ev)
		}
	}
}

func (a *app) finishPaste(text string) {
	switch it := a.tab(); {
	case a.onboard != nil:
	case len(a.modals) > 0:
		a.modalPaste(text)
	case a.box != nil:
		a.box.field.insert(text)
	case a.find != nil:
		a.find.paste(a, text)
	case a.input != nil:
		a.input.paste(text)
	case a.review == nil && len(a.prompts) == 0 && a.command == nil && a.switcher == nil && !a.tabFocused && a.focusedView() == viewGit && a.git.typing:
		a.git.msg += strings.NewReplacer("\r", "", "\n", " ").Replace(text)
	case a.review == nil && len(a.prompts) == 0 && a.command == nil && a.switcher == nil && !a.tabFocused && a.focusedView() == viewSearch:
		a.searchPaste(text)
	case a.command != nil || a.switcher != nil || len(a.prompts) > 0:
	case a.page != nil:
		a.page.paste(a, text)
	case a.tabFocused && a.pipeOn():
		a.pipePaste(text)
	case a.tabFocused && a.curChat() != nil:
		a.curChat().insert(text)
	case !a.tabFocused || it == nil:
		a.message = "Not pasted: click a file or a terminal first."
	case it.term != nil:
		it.term.Paste(text)
	default:
		a.pasteInto(it, text)
	}
}

// addPaste keeps text and line breaks only. Dropping Escape means pasted content
// can't forge the end of a bracketed paste and run as typed input.
func (a *app) addPaste(ev *tcell.EventKey) {
	switch ev.Key() {
	case tcell.KeyRune:
		a.paste.WriteString(string(ev.Rune()))
	case tcell.KeyEnter, tcell.KeyCtrlJ: // A bare line feed arrives as Ctrl+J.
		a.paste.WriteByte('\r')
	case tcell.KeyTab:
		a.paste.WriteByte('\t')
	}
}

func (a *app) handleKey(ev *tcell.EventKey) {
	a.message = ""
	a.aiSync()
	a.termSel = termSelection{}
	if len(a.prompts) > 0 { // Asked before anything else, so no answer gets skipped.
		a.handlePromptKey(ev)
		return
	}
	if a.onboard != nil {
		a.handleOnboardKey(ev)
		return
	}
	if len(a.modals) > 0 {
		a.handleModalKey(ev)
		return
	}
	if a.menu != nil {
		a.handleMenuKey(ev)
		return
	}
	if a.box != nil {
		a.handleBoxKey(ev)
		return
	}
	if a.pageHasKeys() {
		a.pageKey(ev)
		return
	}
	toggle := keymap.Name(ev) == keymap.Toggle
	if toggle && !a.tabFocused && (a.agentTab() != nil || a.curChat() != nil || a.pipeOn()) && a.switcher == nil && a.command == nil && a.find == nil && a.input == nil && a.review == nil {
		a.enterTab() // Ctrl+Space again goes back in: it works from one hand, both ways.
		return
	}
	if term.IsLeaveKey(ev) || toggle { // Q-74: the keys a terminal tab never receives.
		a.tabFocused, a.chord, a.escaped, a.command, a.switcher = false, false, false, nil, nil
		a.closeFind()
		return
	}
	switch {
	case a.switcher != nil:
		a.handleSwitcherKey(ev)
		return
	case a.command != nil:
		a.handleCommandKey(ev)
		return
	case a.find != nil:
		a.handleFindKey(ev)
		return
	case a.input != nil:
		a.handleInputKey(ev)
		return
	case a.review != nil:
		a.handleReviewKey(ev)
		return
	}
	if !a.tabFocused && !a.chord && a.handlePanelKey(ev) { // A chord's second key is the keymap's.
		return
	}
	if a.drawerFocused() {
		a.drawerKey(ev)
		return
	}
	if a.tabFocused && a.pipeOn() {
		a.pipeKey(ev)
		return
	}
	if a.tabFocused && a.curChat() != nil {
		a.chatKey(a.sessions.cur, ev)
		return
	}
	if a.hoverBox != nil {
		a.closeHover() // Any key closes it, as moving on does in VS Code.
	}
	it := a.tab()
	if a.tabFocused && it == nil {
		a.tabFocused = false
	}
	if a.tabFocused && it.term != nil {
		// Alt+ only, because the shell needs Ctrl+W for itself.
		if name := keymap.Name(ev); strings.HasPrefix(name, "alt+") {
			action := a.keys.Lookup(keymap.Global, name)
			if slices.Contains(keymap.FromTerminal, action) || a.aiMode && (action == "tab.previous" || action == "tab.next") {
				a.do(action)
				return
			}
		}
		it.term.Key(ev)
		return
	}
	context := keymap.Panel
	if a.tabFocused {
		context = keymap.Editor
	}
	if context == keymap.Editor && (a.complete != nil && a.completeKey(it, ev) || a.snippetKey(it, ev)) {
		return
	}
	before := a.complete
	a.handleBoundKey(context, it, ev)
	if context == keymap.Editor {
		a.afterEditorKey(it, ev, before)
		a.hintAfterKey(it, ev)
	}
}

// handleBoundKey runs what the keymap says, and types what it doesn't claim. Every
// shortcut has two forms (Q-80): Alt+key on Linux and Windows, and Ctrl+K then key on
// macOS, where Option types special characters by default. Both work everywhere, so no
// OS check is needed.
func (a *app) handleBoundKey(context keymap.Context, it *tabItem, ev *tcell.EventKey) {
	name := keymap.Name(ev)
	escaped := a.escaped
	a.escaped = false
	if a.chord {
		a.chord = false
		if action := a.keys.LookupChord(context, name); action != "" {
			a.do(action)
		}
		return // Any other key cancels the chord.
	}
	if escaped && context == keymap.Editor && name == ":" {
		a.openCommand()
		return
	}
	if action := a.keys.Lookup(context, name); action != "" {
		a.do(action)
		return
	}
	if command := a.pluginKey(name); command != "" {
		a.runPlugin(command)
		return
	}
	if name == "ctrl+k" {
		a.chord = true
		a.message = "Ctrl+K: press the key you'd press with Alt. F1 lists them."
		return
	}
	mods := ev.Modifiers()
	if context == keymap.Editor && ev.Key() == tcell.KeyRune && mods&(tcell.ModCtrl|tcell.ModAlt) == 0 {
		a.editWith(it, func() error { return it.ed.Type(string(ev.Rune())) })
	}
}

func (a *app) openCommand() {
	empty := ""
	a.command = &empty
}

func (a *app) handleCommandKey(ev *tcell.EventKey) {
	text := *a.command
	switch ev.Key() {
	case tcell.KeyEsc:
		a.command = nil
	case tcell.KeyEnter:
		a.command = nil
		a.run(text)
	case tcell.KeyBackspace, tcell.KeyBackspace2:
		if text == "" {
			a.command = nil
		} else {
			r := []rune(text)
			text = string(r[:len(r)-1])
			a.command = &text
		}
	case tcell.KeyRune:
		text += string(ev.Rune())
		a.command = &text
	}
}

// run handles the : commands. Each full name has a short form, as in Neovim (Q-22).
func (a *app) run(line string) {
	fields := strings.Fields(line)
	if len(fields) == 0 {
		return
	}
	if !slices.Contains([]string{"q", "quit", "play", "p", "usage"}, fields[0]) {
		a.closePage()
	}
	it := a.tab()
	switch fields[0] {
	case "q", "quit":
		a.quitCommand()
	case "usage":
		a.toggleUsage()
	case "play", "p":
		a.playCommand(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), fields[0])))
	case "session":
		a.sessionCommand(fields[1:])
	case "ai":
		a.toggleAIMode()
	case "sessions":
		a.do("view.sessions")
	case "update":
		a.updateCommand()
	case "w", "save":
		if it != nil && it.ed != nil {
			a.save(it, func() {})
		} else {
			a.message = "There's no file to save here."
		}
	case "project":
		a.projectCommand(fields[1:])
	case "dir":
		a.dirCommand(fields[1:])
	case "tree":
		a.toggleCombinedTree()
	case "close":
		a.closeTab()
	case "term":
		// The command is split into arguments and never passed through a shell.
		// ponytail: no quoting yet, D3 replaces this with the harness list.
		a.startTab(fields[1:])
	case "split":
		a.splitPane(len(fields) < 2 || fields[1] != "down")
	case "selectall":
		if it != nil && it.ed != nil {
			a.do("select.all_occurrences")
		} else {
			a.message = "There's no file to select in here."
		}
	case "definition":
		a.do("lsp.definition")
	case "rename":
		a.do("lsp.rename")
	case "format":
		a.do("lsp.format")
	case "find":
		a.do("find.open")
	case "replace":
		a.do("find.replace")
	case "view":
		a.moveFilesView()
	case "move": // A terminal goes between the areas. Anything else moves the views.
		if it != nil && it.term != nil {
			a.moveCurrentTab()
		} else {
			a.moveFilesView()
		}
	case "push":
		a.gitPush()
	case "pull":
		a.gitPull()
	case "fetch":
		a.gitFetch()
	case "git":
		a.do("view.git")
	case "search":
		a.do("view.search")
	case "repo":
		a.repoCommand(fields[1:])
	case "plugin":
		a.pluginCommand(fields[1:])
	case "store":
		a.storeCommand()
	case "theme":
		a.themeCommand(fields[1:])
	case "themes":
		a.openThemes()
	case "settings":
		a.openSettingsMenu()
	case "appearance":
		a.openAppearance()
	case "plugins":
		a.openPlugins()
	case "shortcuts", "keys":
		a.openShortcuts()
	case "onboard":
		a.openOnboarding()
	case "wrap":
		a.toggleWrap()
	case "messages":
		a.openMessages()
	case "menu":
		a.openMenuBar(0)
	case "new":
		a.openNewFile()
	case "dock":
		a.toggleDock()
	case "config":
		name, content := "config.toml", config.Template
		if len(fields) > 1 && fields[1] == "keys" {
			name, content = "keys.toml", keymap.Template
		}
		if len(fields) > 1 && fields[1] == "projects" {
			name, content = "projects.toml", project.Template
		}
		a.openSettings(name, content)
	default:
		if a.runPlugin(fields[0]) {
			return
		}
		a.message = "Unknown command: " + fields[0] + ". Try save, new, term, ai, sessions, dock, wrap, settings, appearance, themes, plugins, shortcuts, onboard, menu, split, move, find, definition, rename, format, search, git, push, pull, fetch, repo, config, theme, plugin, store, project, dir, tree, close, update, or q."
	}
}

func (a *app) openSettings(name, content string) {
	path := a.settingsPath(name)
	if err := config.EnsureFile(path, content); err != nil {
		a.message = "Can't create " + name + ": " + err.Error()
		return
	}
	a.openFile(a.dir(), path)
}

func defaultShell() []string {
	if shell := os.Getenv("SHELL"); shell != "" {
		return []string{shell}
	}
	if comspec := os.Getenv("COMSPEC"); comspec != "" {
		return []string{comspec}
	}
	return []string{"sh"}
}

func (a *app) startTab(args []string) {
	if len(args) == 0 {
		args = defaultShell()
	}
	if it, err := a.openTerminal(a.dirPath(), args); err != nil {
		a.message = err.Error()
	} else {
		a.addShellEntry(it)
	}
}

// Switcher, the same for projects and directories.

type switcher struct {
	title  string
	labels []string
	filter string
	sel    int
	pick   func(index int)
	moved  func(index int) // Optional: shows the highlighted choice while choosing.
	cancel func()          // Optional: undoes moved.
}

func (s *switcher) matches() []int {
	var out []int
	for i, label := range s.labels {
		if strings.Contains(strings.ToLower(label), strings.ToLower(s.filter)) {
			out = append(out, i)
		}
	}
	return out
}

// switchTo moves to a project and, if dir isn't negative, one of its folders. It remembers where it came
// from, so that the next switch can start on it: Alt+P and Enter go back and forth between two projects.
func (a *app) switchTo(project, dir int) {
	if project != a.project {
		a.prevProject = a.projects[a.project].Name
	}
	if from := a.dirPath(); dir >= 0 && project == a.project && dir != a.dirOf[project] {
		a.prevDir = from
	}
	a.project = project
	if dir >= 0 {
		a.dirOf[project] = dir
	}
	a.afterSwitch()
}

// afterSwitch shows the new directory's views. Tabs elsewhere keep running (Q-34).
func (a *app) afterSwitch() {
	a.tabFocused = false
	if a.dockHidden { // Focus left in another directory's dock can't go to a tab that isn't showing.
		a.leaveDock(a.dir())
	}
	a.closeFind()
	a.tree().Refresh()
	a.searchDirChanged()
	a.saveState() // So that a crash later only loses what changed since switching.
	a.askAboutMissingDir()
}

func (a *app) handleSwitcherKey(ev *tcell.EventKey) {
	s := a.switcher
	matches := s.matches()
	switch ev.Key() {
	case tcell.KeyEsc:
		a.cancelSwitcher()
	case tcell.KeyEnter:
		a.switcher = nil
		if s.sel < len(matches) {
			s.pick(matches[s.sel])
		}
	case tcell.KeyUp:
		s.sel = max(0, s.sel-1)
	case tcell.KeyDown:
		s.sel = max(0, min(s.sel+1, len(matches)-1))
	case tcell.KeyBackspace, tcell.KeyBackspace2:
		if r := []rune(s.filter); len(r) > 0 {
			s.filter, s.sel = string(r[:len(r)-1]), 0
		}
	case tcell.KeyRune:
		s.filter += string(ev.Rune())
		s.sel = 0
	}
	if now := s.matches(); s.moved != nil && a.switcher == s && s.sel < len(now) {
		s.moved(now[s.sel])
	}
}

func (a *app) cancelSwitcher() {
	if a.switcher != nil && a.switcher.cancel != nil {
		a.switcher.cancel()
	}
	a.switcher = nil
}

// themeCommand is :theme, which shows each theme as it's highlighted, and :theme NAME. The choice is
// written to config.toml, keeping the rest of the file as it is.
func (a *app) themeCommand(args []string) {
	if len(args) > 0 {
		if !slices.Contains(config.Themes, args[0]) {
			a.message = "No theme " + args[0] + ". :theme lists them."
			return
		}
		a.chooseTheme(args[0])
		return
	}
	s := &switcher{title: "Choose a theme", labels: config.Themes}
	s.sel = max(0, slices.Index(config.Themes, a.cfg.UI.Theme))
	s.moved = func(i int) { a.setTheme(config.Themes[i]) }
	s.cancel = func() { a.setTheme(a.cfg.UI.Theme) }
	s.pick = func(i int) { a.chooseTheme(config.Themes[i]) }
	a.switcher = s
}

func (a *app) chooseTheme(name string) {
	a.cfg.UI.Theme = name
	a.setTheme(name)
	if err := config.SetTheme(a.settingsPath("config.toml"), name); err != nil {
		a.message = "Using " + name + " for now, but couldn't save it: " + err.Error()
		return
	}
	a.message = "Theme: " + name
}
