package app

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Juan17la/lazycode/internal/agent"
	"github.com/Juan17la/lazycode/internal/editor"
	"github.com/Juan17la/lazycode/internal/keymap"
	"github.com/Juan17la/lazycode/internal/search"
	"github.com/Juan17la/lazycode/internal/session"
	"github.com/Juan17la/lazycode/internal/syntax"
	"github.com/Juan17la/lazycode/internal/term"
	"github.com/gdamore/tcell/v2"
	"github.com/mattn/go-runewidth"
)

// Native chat (doc 17, O3): a Claude Code thread runs `claude -p` with stream JSON instead of its
// screen, and Orchestrator draws the chat itself, with a composer under it. Any thread can still be
// opened in the tool's own screen, from the ◆ menu, on the same chat.

// modes are Claude Code's permission modes, in the order Shift+Tab goes through them.
var modes = []string{"default", "acceptEdits", "plan", "auto", "bypassPermissions"}

// efforts are the levels --effort takes. Empty is the tool's own default.
var efforts = []string{"", "low", "medium", "high", "xhigh", "max"}

// escTwice is how close together two Escapes must be to interrupt.
const escTwice = 1500 * time.Millisecond

type ciKind int

const (
	ciUser ciKind = iota
	ciText
	ciThinking
	ciTool
	ciApproval
	ciNote
	ciError
)

// chatItem is one block of the chat.
type chatItem struct {
	kind            ciKind
	text            string
	tool, input, id string
	result          string
	done, failed    bool
	open            bool             // A tool call shows its output.
	answer          string           // An approval's, once given.
	code            [][]syntax.Class // Highlighting of text's lines, by rune, worked out once.
	raw             json.RawMessage  // An approval's input.
	questions       []*question      // AskUserQuestion's, and the one being answered.
	at              int
}

// chat is a native thread's state.
type chat struct {
	drv              agent.Driver
	items            []*chatItem
	live             string // Text arriving, before its block ends.
	busy             bool
	model, mode      string
	effort           string
	models, commands []string
	labels           []string // Each of models with its version, as Claude Code describes it.
	context, window  int
	cost             float64
	input            []rune
	cursor           int
	sent             []string // Up goes back through them.
	sentAt           int
	queue            []string // Sent while it worked, waiting for the turn to end.
	scroll           int      // Lines up from the end: 0 follows new text.
	total, page      int      // Lines last drawn, and how many fit, so scrolling up holds still as text arrives.
	escAt            time.Time
	expandAll        bool
	files            []string // The project's, for @, once read.
	suggest          []string
	suggestAt        int
	// O4: what the turns changed, the agent's list, and the diff shown instead of the chat.
	active  time.Time // When the tool last did something, or was sent something.
	turn    int       // Messages sent, so the turn an edit is in.
	prompts []string  // Each turn's message.
	changed []*changedFile
	todos   []todo
	diff    *diffView
	told    string // Said to the tool with the next message, such as that a turn was undone.
	// Usage: the thread's, the running totals the tool last reported, and its plan's limit.
	stats     usageTotals
	ranTokens agent.Tokens
	ranCost   float64
	sentTime  time.Time
	limit     *agent.RateLimit
	statsOpen bool
	statsTop  int
	// The composer as last drawn, its first line shown, and the selection's other end, if any.
	lines     []span
	inTop     int
	anchor    int
	selecting bool
}

// native reports whether a thread is shown as a chat: a pipeline's agent, which the pipeline drives.
// Every other thread is the tool's own screen in a tab.
func (a *app) native(e *sessionEntry) bool {
	return e.Pipeline != "" || e.Headless
}

// curChat is the shown thread's chat, if it's one.
func (a *app) curChat() *chat {
	if e := a.sessions.cur; e != nil && a.aiMode {
		return e.chat
	}
	return nil
}

// awake reports whether a thread is running, as a chat or in a tab.
func (e *sessionEntry) awake() bool { return e.tab != nil || e.chat != nil }

// claudeSaved reports whether Claude Code has saved a chat with this ID, so it can be resumed.
func claudeSaved(id string) string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	found, _ := filepath.Glob(filepath.Join(home, ".claude", "projects", "*", id+".jsonl"))
	if len(found) == 0 {
		return ""
	}
	return found[0]
}

// startChat runs the tool for a thread and shows it. from, if set, is a chat to fork.
func (a *app) startChat(e *sessionEntry, h session.Harness, from string) bool {
	if !a.wakeChat(e, h, from) {
		return false
	}
	a.enterOrchestrator()
	a.sessions.cur, a.sessions.past = e, nil
	a.tabFocused = true
	return true
}

// wakeChat runs the tool for a thread, leaving what's shown as it is.
func (a *app) wakeChat(e *sessionEntry, h session.Harness, from string) bool {
	if _, err := os.Stat(e.Dir); err != nil {
		a.message = e.Name + "'s folder is missing: " + e.Dir
		return false
	}
	c := &chat{mode: either(e.Mode == "", "default", e.Mode), model: e.Model, effort: e.Effort}
	if path := claudeSaved(e.ID); path != "" && from == "" {
		if turns, err := session.Read(session.Past{Harness: e.Harness, Path: path}); err == nil {
			c.items = itemsOf(turns)
		}
	}
	c.active = time.Now()
	e.chat = c
	if !a.runChat(e, h, from) {
		e.chat = nil
		return false
	}
	e.status, e.Used = session.Running, time.Now()
	return true
}

// runChat starts the tool behind a chat. Events from a tool that's since been replaced are dropped.
func (a *app) runChat(e *sessionEntry, h session.Harness, from string) bool {
	c := e.chat
	var drv agent.Driver
	started := make(chan struct{})
	on := func(ev agent.Event) {
		<-started
		a.post(func() {
			if e.chat == c && c.drv == drv {
				a.chatEvent(e, ev)
			}
		})
	}
	env := term.ToolEnv(os.Environ())
	perms := permPreset(permAsk)
	if e.Approve == permCustom {
		perms = decodePerms(e.Perms)
	}
	switch {
	case e.Headless && h.Format == "opencode": // OpenCode's own session ID, once it has made one.
		mode := c.mode
		if e.Approve == permCustom { // The table decides, not --auto.
			mode = either(noAsking(perms, catEdit) == deny, "plan", "default")
			env = append(env, "OPENCODE_CONFIG_CONTENT="+openCodePerms(perms))
		}
		drv = agent.StartOpenCode(h.Command, e.Dir, e.ToolID, env, c.model, c.effort, mode, on)
	case e.Headless && h.Format == "codex":
		mode, extra := c.mode, []string(nil)
		if e.Approve == permCustom {
			mode, extra = codexPerms(perms)
		}
		x := agent.StartCodex(h.Command, e.Dir, e.ToolID, env, c.model, c.effort, mode, on)
		x.Extra = extra
		drv = x
	case e.Headless && (h.Format == "gemini" || h.Format == "text"):
		spec := agent.Spec{Command: h.Command, Format: h.Format, Args: h.HeadlessArgs, ModelArgs: h.ModelArgs, EffortArgs: h.EffortArgs,
			ResumeArgs: h.ResumeHeadlessArgs, PermArgs: genericPerms(h.PermArgs, perms)}
		drv = agent.StartExec(spec, e.Dir, e.ToolID, env, c.model, c.effort, on)
	case e.Headless && h.Format != "claude":
		a.message = h.Name + " can't run as a chat: give its harness a format and headless_args."
		return false
	default:
		id, resume := e.ID, claudeSaved(e.ID) != ""
		if from != "" {
			id, resume = from, true
		}
		args := append(agent.ClaudeArgs(h.Command, id, resume, c.mode, c.model, c.effort), e.lean...)
		if from != "" {
			args = append(args, "--fork-session", "--session-id", e.ID)
		}
		claude, err := agent.StartClaude(e.Dir, args, env, on)
		if err != nil {
			a.message = h.Name + " didn't start: " + err.Error()
			return false
		}
		drv = claude
	}
	c.drv = drv
	close(started)
	return true
}

// chatEvent applies what the tool did.
func (a *app) chatEvent(e *sessionEntry, ev agent.Event) {
	c := e.chat
	c.active = time.Now()
	add := func(it *chatItem) { c.items = append(c.items, it) }
	viewing := a.aiMode && a.sessions.cur == e
	switch ev.Kind {
	case agent.Init:
		if len(ev.Models) > 0 {
			c.models, c.labels = ev.Models, ev.Labels
		}
		if ev.Model != "" {
			c.commands, c.mode = ev.Commands, ev.Mode
			if c.model == "" {
				c.model = ev.Model
			}
		}
	case agent.Delta:
		c.live += ev.Text
	case agent.Text:
		c.live = ""
		add(&chatItem{kind: ciText, text: ev.Text})
	case agent.Thinking:
		if n := len(c.items); n == 0 || c.items[n-1].kind != ciThinking {
			add(&chatItem{kind: ciThinking})
		}
	case agent.ToolCall:
		if ev.Path != "" {
			c.noteEdit(ev)
		}
		if n := len(c.todos); strings.HasPrefix(ev.Tool, "Todo") || strings.HasPrefix(ev.Tool, "Task") {
			c.noteTodos(ev.Tool, ev.Raw)
			if len(c.todos) != n || ev.Tool == "TodoWrite" {
				ev.Input = fmt.Sprintf("%d to do", len(c.todos))
			}
		}
		add(&chatItem{kind: ciTool, tool: ev.Tool, input: ev.Input, id: ev.ID})
		a.noteTool(e, ev.Tool)
	case agent.ToolResult:
		for _, it := range slices.Backward(c.items) {
			if it.kind == ciTool && it.id == ev.ID {
				it.result, it.failed, it.done = clip(ev.Text), ev.IsError, true
				if ev.IsError {
					c.dropEdit(ev.ID)
				}
				break
			}
		}
	case agent.Approval:
		it := &chatItem{kind: ciApproval, tool: ev.Tool, input: ev.Input, id: ev.ID, raw: ev.Raw}
		if ev.Tool == "AskUserQuestion" {
			it.questions = parseQuestions(ev.Raw)
		}
		add(it)
		if it.questions == nil {
			switch answer, why := a.approvalFor(e, ev.Tool, ev.Raw); answer {
			case allow:
				a.answerTool(e, it, true, false)
				it.answer = "Allowed: " + why
				return
			case deny:
				a.answerTool(e, it, false, false)
				it.answer = "Denied: " + why + " isn't allowed in this pipeline"
				return
			}
		}
		e.status = session.Attention
		if !viewing {
			a.sessions.send(e.Name, pick(it.questions != nil, "Claude Code has a question", ev.Tool+" is asking to run"))
		}
	case agent.Session:
		e.ToolID = ev.ID
		a.saveSessions()
	case agent.UserEcho:
		add(&chatItem{kind: ciNote, text: ev.Text})
	case agent.Usage:
		c.context = ev.Context
	case agent.Limit:
		c.limit = ev.Limit
		a.pipeWatchLimit(e, ev.Limit)
	case agent.Mode:
		c.mode, e.Mode = ev.Mode, ev.Mode
		a.saveSessions()
	case agent.Done:
		c.busy, c.live = false, ""
		a.noteTurn(e, ev)
		c.cost = c.stats.Cost
		if ev.Window > 0 {
			c.window = ev.Window
		}
		if ev.IsError {
			add(&chatItem{kind: ciError, text: either(ev.Text == "", "The turn failed.", ev.Text)})
		}
		if len(c.queue) > 0 {
			next := c.queue[0]
			c.queue = c.queue[1:]
			a.sendNow(c, next)
			return
		}
		e.status = session.Running
		if a.pipeDone(e) {
			return
		}
		if !viewing {
			e.status = session.Attention
			a.sessions.send(e.Name, "Finished")
		}
	case agent.Exited:
		c.drv, c.busy = nil, false
		e.status = session.Exited
		a.pipeDone(e)
		add(&chatItem{kind: ciError, text: e.Harness + " stopped. " + either(ev.Text == "", "", ev.Text+" ") + "Enter in the sidebar starts it again."})
	}
}

// sendChat sends what's typed, or queues it while a turn is running.
func (a *app) sendChat(c *chat, text string) {
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	if a.threadCommand(c, text) {
		return
	}
	c.sent, c.sentAt = append(c.sent, text), len(c.sent)+1
	c.scroll = 0
	if c.drv == nil && !a.unpark(a.chatEntry(c)) {
		a.message = "The tool isn't running. Enter in the sidebar starts it again."
		return
	}
	if c.busy {
		c.queue = append(c.queue, text)
		return
	}
	a.sendNow(c, text)
}

func (a *app) sendNow(c *chat, text string) {
	c.active = time.Now()
	c.items = append(c.items, &chatItem{kind: ciUser, text: text})
	c.busy = true
	c.turn++
	c.sentTime = time.Now()
	if c.turn == 1 && len(c.items) == 1 { // A new thread's first message.
		a.usageLog().Threads++
	}
	c.prompts = append(c.prompts, text)
	c.drv.Send(c.told + text)
	c.told = ""
}

// pendingApproval is the first approval still waiting for an answer.
func (c *chat) pendingApproval() *chatItem {
	for _, it := range c.items {
		if it.kind == ciApproval && it.answer == "" {
			return it
		}
	}
	return nil
}

func (a *app) answerTool(e *sessionEntry, it *chatItem, allow, always bool) {
	c := e.chat
	if c == nil || c.drv == nil {
		return
	}
	c.drv.Answer(it.id, allow, always)
	it.answer = pick(allow, pick(always, "Allowed from now on", "Allowed once"), "Denied")
	if c.pendingApproval() == nil {
		e.status = session.Running
	}
}

// interrupt stops the running turn. Queued messages stay queued, and go once it has stopped.
func (a *app) interrupt(c *chat) {
	if c.drv != nil && c.busy {
		c.drv.Interrupt()
		a.message = "Interrupted."
	}
}

// stopChat stops a thread's tool. Its chat is saved by the tool, and resumes.
func (e *sessionEntry) stopChat() {
	if e.chat != nil && e.chat.drv != nil {
		e.chat.drv.Close()
	}
	e.chat = nil
	e.status = session.Sleeping
}

// parkChat stops a chat's tool to free its memory, and keeps the chat: what's sent to it starts the
// tool again on the same conversation. What the stopped tool still says is dropped, as it's no longer
// the chat's, so it doesn't read as a crash.
func (e *sessionEntry) parkChat() {
	c := e.chat
	if c == nil || c.drv == nil {
		return
	}
	c.drv.Close()
	c.drv, c.busy, c.live = nil, false, ""
	for _, it := range c.items { // Its questions can't be answered now.
		if it.kind == ciApproval && it.answer == "" {
			it.answer = "Not answered: the agent was stopped"
		}
	}
	if e.status == session.Running {
		e.status = session.Sleeping
	}
}

// unpark starts a stopped chat's tool again, on the same conversation, and reports whether it did.
func (a *app) unpark(e *sessionEntry) bool {
	if e == nil || e.chat == nil || e.chat.drv != nil {
		return e != nil && e.chat != nil && e.chat.drv != nil
	}
	h, ok := a.harness(e.Harness)
	if !ok || !a.runChat(e, h, "") {
		return false
	}
	e.chat.active = time.Now()
	e.status, e.Used = session.Running, time.Now()
	return true
}

// chatEntry is the thread a chat belongs to.
func (a *app) chatEntry(c *chat) *sessionEntry {
	for _, e := range a.sessions.entries {
		if e.chat == c {
			return e
		}
	}
	return nil
}

// maybePark stops a chat's tool once it has been idle a while (doc 10, Q-77), as a tab's tool sleeps. A
// pipeline's agent goes after a minute, as its pipeline starts it again when it needs it.
func (a *app) maybePark(e *sessionEntry, now time.Time) {
	c := e.chat
	if c.drv == nil || c.busy || len(c.queue) > 0 || c.pendingApproval() != nil || a.cfg.Sessions.SleepAfterMinutes == 0 {
		return
	}
	after := time.Duration(a.cfg.Sessions.SleepAfterMinutes) * time.Minute
	switch {
	case e.Pipeline != "":
		if p := a.pipe; p != nil && (p.busy[e] || p.halted[e]) {
			return
		}
		after = time.Minute
	case a.curChat() == c:
		return
	}
	if now.Sub(c.active) >= after {
		e.parkChat()
	}
}

// maxResult is the most of a tool's output a chat keeps. Reading a large file or a long log would
// otherwise stay in memory for as long as the chat does.
const maxResult = 64 << 10

// clip keeps the start of a tool's output, copied so the rest can be freed.
func clip(s string) string {
	if len(s) <= maxResult {
		return s
	}
	cut := maxResult
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return strings.Clone(s[:cut]) + fmt.Sprintf("\n… %d KB more, not kept", (len(s)-cut)>>10)
}

// restartChat starts the tool again on the same chat, for what only a new start can change.
func (a *app) restartChat(e *sessionEntry) {
	h, ok := a.harness(e.Harness)
	if !ok || e.chat == nil {
		return
	}
	if e.chat.drv != nil {
		e.chat.drv.Close()
	}
	a.runChat(e, h, "")
}

// The composer's keys.

func (a *app) chatKey(e *sessionEntry, ev *tcell.EventKey) {
	c := e.chat
	name := keymap.Name(ev)
	if strings.HasPrefix(name, "alt+") && name != "alt+enter" {
		if action := a.keys.Lookup(keymap.Global, name); action != "" {
			a.do(action)
			return
		}
	}
	if c.diff != nil {
		a.diffKey(e, name)
		return
	}
	if it := c.pendingApproval(); it != nil && it.questions != nil {
		a.askKey(e, it, name)
		return
	}
	if it := c.pendingApproval(); it != nil {
		switch name {
		case "y", "enter":
			a.answerTool(e, it, true, false)
		case "a":
			a.answerTool(e, it, true, true)
		case "n", "esc":
			a.answerTool(e, it, false, false)
		default:
			a.message = "y allows it once, a always, n denies it."
		}
		return
	}
	// The selection: Shift and the arrows make it, Ctrl+C copies it, Ctrl+X cuts it, and typing
	// replaces it. Any other key lets it go.
	editing := name == "backspace" || name == "delete" || name == "alt+enter" || name == "ctrl+j" ||
		ev.Key() == tcell.KeyRune && ev.Modifiers()&(tcell.ModCtrl|tcell.ModAlt) == 0
	switch name {
	case "ctrl+c", "ctrl+x":
		if text := c.selected(); text != "" {
			a.copyText(text)
			if name == "ctrl+x" {
				c.cutSel()
				a.suggestFor(c)
			}
			a.message = either(name == "ctrl+x", "Cut.", "Copied.")
		}
		return
	case "shift+left", "shift+right", "shift+up", "shift+down", "shift+home", "shift+end":
		if !c.selecting {
			c.anchor, c.selecting = c.cursor, true
		}
		switch name {
		case "shift+left":
			c.cursor = max(0, c.cursor-1)
		case "shift+right":
			c.cursor = min(len(c.input), c.cursor+1)
		case "shift+up", "shift+down":
			if !c.moveLine(pick(name == "shift+up", -1, 1)) {
				c.cursor = pick(name == "shift+up", 0, len(c.input))
			}
		case "shift+home":
			c.cursor, _ = c.lineEnds()
		case "shift+end":
			_, c.cursor = c.lineEnds()
		}
		return
	}
	if !editing {
		c.selecting = false
	}
	switch name {
	case "esc":
		switch {
		case c.statsOpen:
			c.statsOpen = false
		case len(c.suggest) > 0:
			c.suggest = nil
		case c.busy && time.Since(c.escAt) < escTwice:
			a.interrupt(c)
		case c.busy:
			c.escAt = time.Now()
			a.message = "Esc again interrupts it."
		default:
			a.tabFocused = false
		}
		return
	case "enter":
		if w, _ := c.word(); len(c.suggest) > 0 && c.suggest[c.suggestAt] != w { // Typed out in full, it's sent.
			c.accept()
			return
		}
		c.suggest = nil
		text := string(c.input)
		c.input, c.cursor = nil, 0
		a.sendChat(c, text)
		return
	case "tab":
		if len(c.suggest) > 0 {
			c.accept()
		}
		return
	case "shift+tab":
		a.setMode(e, modes[(slices.Index(modes, c.mode)+1)%len(modes)])
		return
	case "alt+enter", "ctrl+j":
		c.insert("\n")
	case "backspace":
		if !c.cutSel() && c.cursor > 0 {
			c.input = slices.Delete(c.input, c.cursor-1, c.cursor)
			c.cursor--
		}
	case "delete":
		if !c.cutSel() && c.cursor < len(c.input) {
			c.input = slices.Delete(c.input, c.cursor, c.cursor+1)
		}
	case "left":
		c.cursor = max(0, c.cursor-1)
	case "right":
		c.cursor = min(len(c.input), c.cursor+1)
	case "home", "ctrl+a": // The line's start, and then the whole message's.
		if start, _ := c.lineEnds(); c.cursor != start {
			c.cursor = start
		} else {
			c.cursor = 0
		}
	case "end", "ctrl+e":
		if _, end := c.lineEnds(); c.cursor != end {
			c.cursor = end
		} else {
			c.cursor = len(c.input)
		}
	case "ctrl+u":
		c.input, c.cursor = nil, 0
	case "up", "down":
		if len(c.suggest) > 0 {
			c.suggestAt = (c.suggestAt + pick(name == "up", len(c.suggest)-1, 1)) % len(c.suggest)
			return
		}
		if c.moveLine(pick(name == "up", -1, 1)) { // Within a message of several lines, first.
			return
		}
		c.sentAt = max(0, min(len(c.sent), c.sentAt+pick(name == "up", -1, 1)))
		c.input = nil
		if c.sentAt < len(c.sent) {
			c.input = []rune(c.sent[c.sentAt])
		}
		c.cursor = len(c.input)
		return
	case "pgup", "pgdn":
		page := max(1, pick(c.page > 3, c.page-2, 10)) // A screen at a time, keeping two lines to read on from.
		c.scroll = max(0, c.scroll+pick(name == "pgup", page, -page))
		return
	case "ctrl+o":
		c.expandAll = !c.expandAll
		return
	case "ctrl+r":
		if len(c.sent) > 0 {
			a.sendChat(c, c.sent[len(c.sent)-1])
		}
		return
	default:
		if ev.Key() == tcell.KeyRune && ev.Modifiers()&(tcell.ModCtrl|tcell.ModAlt) == 0 {
			c.insert(string(ev.Rune()))
		}
	}
	a.suggestFor(c)
}

func (c *chat) insert(text string) {
	r := []rune(strings.ReplaceAll(text, "\r", "\n"))
	c.cutSel() // Typing over a selection replaces it.
	c.input = slices.Insert(c.input, c.cursor, r...)
	c.cursor += len(r)
}

// word is the word the cursor is at the end of, and where it starts.
func (c *chat) word() (string, int) {
	start := c.cursor
	for start > 0 && c.input[start-1] != ' ' && c.input[start-1] != '\n' {
		start--
	}
	return string(c.input[start:c.cursor]), start
}

// suggestFor lists what @ or / could finish: the project's files, or the tool's commands.
func (a *app) suggestFor(c *chat) {
	c.suggest, c.suggestAt = nil, 0
	w, start := c.word()
	switch {
	case strings.HasPrefix(w, "/") && start == 0:
		for _, cmd := range slices.Concat(threadCommands, slices.DeleteFunc(slices.Clone(c.commands), func(c string) bool { return slices.Contains(threadCommands, c) })) {
			if strings.HasPrefix(cmd, w[1:]) {
				c.suggest = append(c.suggest, "/"+cmd)
			}
		}
	case strings.HasPrefix(w, "@"):
		if c.files == nil {
			c.files = []string{}
			dir := a.dirPath()
			if e := a.sessions.cur; e != nil && e.chat == c {
				dir = e.Dir // A worktree's own files.
			}
			go func() {
				files, _ := search.Files(context.Background(), dir)
				a.post(func() { c.files = files; a.suggestFor(c) })
			}()
		}
		for _, f := range c.files {
			if strings.Contains(strings.ToLower(f), strings.ToLower(w[1:])) {
				c.suggest = append(c.suggest, "@"+f)
			}
		}
	}
	if len(c.suggest) > 8 {
		c.suggest = c.suggest[:8]
	}
}

func (c *chat) accept() {
	_, start := c.word()
	pick := []rune(c.suggest[c.suggestAt] + " ")
	c.input = slices.Concat(c.input[:start], pick, c.input[c.cursor:])
	c.cursor = start + len(pick)
	c.suggest = nil
}

// The ◆ menu's thread items.

func (a *app) setMode(e *sessionEntry, mode string) {
	c := e.chat
	c.mode, e.Mode = mode, mode
	if c.drv != nil {
		c.drv.SetMode(mode)
	}
	a.saveSessions()
}

func (a *app) chooseMode() {
	e := a.sessions.cur
	if a.curChat() == nil {
		a.message = "This thread is in its tool's own screen: use the tool's commands there."
		return
	}
	a.switcher = &switcher{title: "Permission mode", labels: modes, pick: func(i int) { a.setMode(e, modes[i]) }}
}

func (a *app) chooseModel() {
	if e := a.sessions.cur; e != nil && a.curChat() != nil {
		a.chooseModelFor(e)
		return
	}
	a.message = "This thread is in its tool's own screen: use the tool's commands there."
}

func (a *app) chooseEffort() {
	if e := a.sessions.cur; e != nil && a.curChat() != nil {
		a.chooseEffortFor(e)
		return
	}
	a.message = "This thread is in its tool's own screen: use the tool's commands there."
}

// chatModels are the models a thread can switch to, with how each reads: the ones its tool reported,
// or else the ones LazyCode knows for it.
func (a *app) chatModels(e *sessionEntry) (ids, labels []string) {
	c := e.chat
	if len(c.models) > 0 {
		ids = c.models
		if len(c.labels) == len(c.models) {
			return ids, c.labels
		}
	} else if e.Harness == "Claude Code" || a.pipe != nil {
		ids = slices.DeleteFunc(a.providerModels(e.Harness), func(m string) bool { return m == "" })
	}
	for _, m := range ids {
		labels = append(labels, a.modelLabel(e.Harness, m))
	}
	return ids, labels
}

func (a *app) chooseModelFor(e *sessionEntry) {
	ids, labels := a.chatModels(e)
	if len(ids) == 0 {
		a.message = e.Harness + " hasn't said which models it has yet. /model <name> sets one by name."
		return
	}
	a.switcher = &switcher{title: "Model", labels: labels, pick: func(i int) { a.setChatModel(e, ids[i]) }}
}

// findModel is the model a name stands for: one of ids by its ID or how it reads ("opus 5.5",
// "Sonnet-5"), or the name as it is, for the tool to take or refuse.
func (a *app) findModel(e *sessionEntry, name string) string {
	squash := func(s string) string {
		return strings.NewReplacer(" ", "", "-", "", ".", "", "_", "").Replace(strings.ToLower(s))
	}
	ids, labels := a.chatModels(e)
	for i, id := range ids {
		if squash(id) == squash(name) || i < len(labels) && squash(labels[i]) == squash(name) {
			return id
		}
	}
	if e.Harness == "Claude Code" {
		for _, m := range claudeModels {
			if squash(m.label) == squash(name) || squash(strings.TrimPrefix(m.id, "claude-")) == squash(name) {
				return m.id
			}
		}
	}
	return name
}

// setChatModel switches a thread's model, from its next message, and says so in the chat.
func (a *app) setChatModel(e *sessionEntry, model string) {
	c := e.chat
	c.model, e.Model = model, model
	if c.drv != nil {
		c.drv.SetModel(model)
	}
	a.saveSessions()
	c.items = append(c.items, &chatItem{kind: ciNote, text: "Model: " + a.modelLabel(e.Harness, model) + either(c.busy, ", from the next turn", "")})
	c.scroll = 0
}

// chatEfforts are the efforts a thread's tool takes, "" for its default first.
func (a *app) chatEfforts(e *sessionEntry) []string { return a.providerEfforts(e.Harness) }

func (a *app) chooseEffortFor(e *sessionEntry) {
	levels := a.chatEfforts(e)
	labels := slices.Clone(levels)
	for i, l := range labels {
		if l == "" {
			labels[i] = "The tool's default"
		}
	}
	a.switcher = &switcher{title: "Effort", labels: labels, pick: func(i int) { a.setChatEffort(e, levels[i]) }}
}

// setChatEffort sets a thread's effort. Only a new start takes it, so the tool restarts on the same
// conversation, once the turn working ends.
func (a *app) setChatEffort(e *sessionEntry, effort string) {
	c := e.chat
	if c.busy {
		a.message = "Effort changes once this turn ends: try again then."
		return
	}
	c.effort, e.Effort = effort, effort
	a.saveSessions()
	c.items = append(c.items, &chatItem{kind: ciNote, text: "Effort: " + either(effort == "", "the tool's default", effort)})
	c.scroll = 0
	a.restartChat(e)
}

// threadOf is the thread a chat is of.
func (a *app) threadOf(c *chat) *sessionEntry {
	for _, e := range a.sessions.entries {
		if e.chat == c {
			return e
		}
	}
	return nil
}

// threadCommands are the slash commands LazyCode answers itself, as `claude -p` doesn't take them.
var threadCommands = []string{"model", "effort", "stats", "usage"}

// threadCommand runs /model or /effort, with a name or level, or without one to pick from a list,
// or /stats (or /usage), which drops the usage stats down.
// It reports whether text was one of them.
func (a *app) threadCommand(c *chat, text string) bool {
	name, arg, _ := strings.Cut(text, " ")
	arg = strings.TrimSpace(arg)
	if !slices.Contains(threadCommands, strings.TrimPrefix(name, "/")) || !strings.HasPrefix(name, "/") {
		return false
	}
	e := a.threadOf(c)
	if e == nil {
		return false
	}
	c.sent, c.sentAt = append(c.sent, text), len(c.sent)+1
	switch name {
	case "/stats", "/usage":
		c.statsOpen, c.statsTop = true, 0
	case "/model":
		if arg == "" {
			a.chooseModelFor(e)
		} else {
			a.setChatModel(e, a.findModel(e, arg))
		}
	case "/effort":
		levels := a.chatEfforts(e)
		switch {
		case arg == "":
			a.chooseEffortFor(e)
		case arg == "default" || arg == "auto":
			a.setChatEffort(e, "")
		case slices.Contains(levels, strings.ToLower(arg)):
			a.setChatEffort(e, strings.ToLower(arg))
		default:
			a.message = "Effort: one of " + strings.Join(slices.DeleteFunc(slices.Clone(levels), func(l string) bool { return l == "" }), ", ") + ", or default."
		}
	}
	return true
}

// Drawing.

// chatLine is one screen line of the chat. A message starts with a mark in the gutter: ❯ for the user's,
// ● for the tool's answers. The user's messages sit on their own shade, so each turn starts plainly.
type chatLine struct {
	mark       string
	markStyle  tcell.Style
	text       string
	style      tcell.Style
	classes    []syntax.Class // Per rune, for code.
	styles     []tcell.Style  // Per rune, for markdown and tool lines: over style and classes.
	right      string         // Kept to the right edge, such as a tool's ✓.
	rightStyle tcell.Style
	fill       tcell.Color // A background behind the line: the user's own shade, or code's.
	inset      bool        // The fill starts at the text, not the gutter, as a block of code does.
	click      func()
}

// chatGutter is the columns before a chat line's text: a space, the mark, a space.
const chatGutter = 3

// chatMaxW is the widest a chat's column gets, so lines stay easy to read on a wide screen.
const chatMaxW = 110

// readable is the column a chat is drawn in: a margin on each side, centred once it reaches chatMaxW.
func readable(r rect) rect {
	pad := max(pick(r.w >= 60, 3, 1), (r.w-chatMaxW)/2)
	return rect{r.x + pad, r.y, r.w - 2*pad, r.h}
}

// modeBadge is how a permission mode reads, in the colour that warns how far the agent may go.
func modeBadge(mode string) (string, string) {
	switch mode {
	case "plan":
		return "⏸ plan mode", "cyan"
	case "acceptEdits":
		return "⏵⏵ accept edits", "yellow"
	case "auto":
		return "⏵⏵ auto", "green"
	case "bypassPermissions":
		return "⚠ bypass permissions", "red"
	}
	return "ask before edits", ""
}

// itemsOf makes a saved session's turns into a chat's items.
func itemsOf(turns []session.Turn) []*chatItem {
	var items []*chatItem
	for _, t := range turns {
		switch t.Role {
		case "user":
			items = append(items, &chatItem{kind: ciUser, text: t.Text})
		case "assistant":
			items = append(items, &chatItem{kind: ciText, text: t.Text})
		default:
			items = append(items, &chatItem{kind: ciTool, tool: t.Text, done: true})
		}
	}
	return items
}

// chatLines lays a chat out at width columns of text. Tool calls in a row stay together, and a blank
// line sets apart everything else.
func (a *app) chatLines(e *sessionEntry, c *chat, tool string, width int) []chatLine {
	var out []chatLine
	add := func(mark, text string, style tcell.Style) {
		for i, line := range wrapText(text, width) {
			out = append(out, chatLine{mark: pick(i == 0, mark, ""), markStyle: a.th.accent, text: line, style: style})
		}
	}
	quiet := func(it *chatItem) bool { // A step of the work, not a message.
		return it.kind == ciTool || it.kind == ciThinking || (it.kind == ciApproval && it.answer != "")
	}
	for n, it := range c.items {
		if n > 0 && !(quiet(it) && quiet(c.items[n-1])) {
			out = append(out, chatLine{})
		}
		switch it.kind {
		case ciUser: // On their own shade, with a line of room above and below, so they read as yours.
			out = append(out, chatLine{fill: a.th.mine})
			for i, para := range strings.Split(it.text, "\n") {
				for j, line := range wrapText(para, width-1) {
					out = append(out, chatLine{mark: pick(i == 0 && j == 0, "❯", ""), markStyle: a.th.success, text: line, style: a.th.primary, fill: a.th.mine})
				}
			}
			out = append(out, chatLine{fill: a.th.mine})
		case ciText:
			out = append(out, a.markdown(it, width)...)
		case ciThinking:
			out = append(out, chatLine{text: "∴ Thought", style: a.th.muted.Italic(true)})
		case ciTool:
			mark, markStyle := "…", a.th.accent
			if it.done {
				mark, markStyle = pick(it.failed, "✗", "✓"), pick(it.failed, a.th.err, a.th.icon["green"])
			}
			it := it
			l := a.toolLine(it, it.open || c.expandAll)
			l.right, l.rightStyle, l.click = mark, markStyle, func() { it.open = !it.open }
			out = append(out, l)
			if (it.open || c.expandAll) && it.result != "" { // Output reads as code, on code's shade.
				out = append(out, a.outputLines(it)...)
			}
		case ciApproval:
			if it.answer != "" {
				what := it.tool + "  " + oneLine(it.input)
				if it.questions != nil {
					what = oneLine(it.questions[0].text)
				}
				out = append(out, chatLine{text: "◆ " + what, style: a.th.muted, right: it.answer, rightStyle: a.th.muted})
				continue
			}
			if it.questions != nil {
				out = append(out, a.questionLines(e, it, width)...)
				break
			}
			// The command, or what it works on, on code's shade, so it's read before it's allowed.
			st := a.mdStyles(a.th.icon["yellow"].Bold(true))
			var ask styled
			ask.add("◆ "+it.tool+" asks to run: ", st.text)
			ask.add(oneLine(it.input), st.code)
			for _, part := range wrapStyled(ask, width) {
				out = append(out, chatLine{text: string(part.text), styles: part.styles, style: st.text})
			}
			out = append(out, chatLine{text: "[y] Allow once   [a] Always   [n] Deny", style: a.th.accent})
		case ciNote:
			add("", it.text, a.th.muted)
		case ciError:
			add("✗", it.text, a.th.err)
		}
	}
	if c.live != "" {
		if len(out) > 0 {
			out = append(out, chatLine{})
		}
		// As markdown, like the answer it becomes, without highlighting code that's still arriving.
		live := &chatItem{kind: ciText, text: c.live, code: make([][]syntax.Class, strings.Count(c.live, "\n")+1)}
		out = append(out, a.markdown(live, width)...)
	}
	return out
}

// drawChat draws the chat, the composer under it, and a line about the thread.
func (a *app) drawChat(e *sessionEntry, r rect) {
	c := e.chat
	maxX := r.x + r.w
	focused := a.tabFocused && !a.drawerFocused()
	// Bottom up: the line about the thread, the composer, then what's above it.
	status := r.y + r.h - 1
	// The composer's lines, laid out as the cursor and the mouse find them, up to 6 in sight.
	inputW := max(1, r.w-chatGutter-1)
	c.lines = wrapSpans(c.input, inputW)
	cur := spanAt(c.lines, c.cursor)
	rows := min(6, len(c.lines))
	c.inTop = max(0, min(c.inTop, cur, len(c.lines)-rows))
	if cur >= c.inTop+rows {
		c.inTop = cur - rows + 1
	}
	composer := status - rows
	a.fillBorder(rect{r.x, composer - 1, r.w, 1}, pick(focused, a.th.borderFocus, a.th.border))
	if label, colour := modeBadge(c.mode); colour != "" { // On the composer's edge, where it can't be missed.
		label = " " + label + " · Shift+Tab "
		a.put(maxX-1-runewidth.StringWidth(label), composer-1, maxX, label, a.th.icon[colour].Bold(true))
	}
	var above []string
	switch {
	case len(c.suggest) > 0:
		above = c.suggest
	case len(c.queue) > 0:
		for _, q := range c.queue {
			above = append(above, "queued: "+oneLine(q))
		}
	}
	if c.busy {
		above = append(above, "✻ Working… Esc twice interrupts")
	}
	top := composer - 1 - len(above)
	barY := -1
	if c.turn > 0 || c.stats.Turns > 0 { // Usage, once there's a first message.
		barY = composer - 2
		top--
		a.drawUsageBar(e, rect{r.x, barY, r.w, 1})
	}
	for i, s := range above {
		style := pick(c.busy && i == len(above)-1, a.th.accent, a.th.muted)
		if len(c.suggest) > 0 && i == c.suggestAt {
			style = a.th.active
		}
		a.put(r.x+chatGutter, top+i, maxX, s, style)
	}

	if dh := e.drawerHeight(top - r.y); dh > 0 { // The terminal drawer, above the composer.
		top -= dh
		a.drawDrawer(e, rect{r.x, top, r.w, dh})
	}

	// The chat, which follows the end unless scrolled up.
	area := rect{r.x, r.y, r.w, max(0, top-r.y)}
	lines := a.chatLines(e, c, strings.ToLower(strings.Fields(e.Harness)[0]), max(10, r.w-chatGutter-3))
	first := c.place(len(lines), area.h)
	a.drawChatLines(lines, area, first)
	a.hits = append(a.hits, hit{area: area, click: func(int, int, tcell.ModMask) {}, wheel: func(delta int) { c.scroll = max(0, c.scroll-3*delta) }})
	if c.scroll > 0 && area.h > 0 { // Where the rest went, and a way back to it.
		more := fmt.Sprintf(" ↓ %d more ", c.scroll)
		mx := maxX - 1 - runewidth.StringWidth(more)
		y := area.y + area.h - 1
		a.put(mx, y, maxX, more, a.pill("accent"))
		a.hits = append(a.hits, hit{area: rect{mx, y, runewidth.StringWidth(more), 1}, click: func(int, int, tcell.ModMask) { c.scroll = 0 }})
	}
	if it := c.pendingApproval(); it != nil { // The buttons, as clicks too.
		for i, l := range lines[first:min(len(lines), first+area.h)] {
			if strings.HasPrefix(l.text, "[y] Allow once") {
				y := area.y + i
				for _, b := range []struct {
					x, w          int
					allow, always bool
				}{{0, 14, true, false}, {17, 10, true, true}, {30, 8, false, false}} {
					b := b
					a.hits = append(a.hits, hit{area: rect{r.x + chatGutter + b.x, y, b.w, 1}, click: func(int, int, tcell.ModMask) { a.answerTool(e, it, b.allow, b.always) }})
				}
			}
		}
	}

	// The composer, with what's selected on the selection's shade.
	from, to, sel := c.selRange()
	for i := 0; i < rows; i++ {
		l := c.lines[c.inTop+i]
		y := composer + i
		a.put(r.x+1, y, r.x+chatGutter, pick(i == 0, pick(c.inTop == 0, "❯", "…"), ""), pick(focused, a.th.accent, a.th.muted))
		x := r.x + chatGutter
		for j := l.from; j < l.to && x < maxX; j++ {
			ch := c.input[j]
			if ch == '\n' {
				continue
			}
			a.screen.SetContent(x, y, ch, nil, pick(sel && j >= from && j < to, a.th.active, a.th.primary))
			x += max(1, runewidth.RuneWidth(ch))
		}
	}
	if c.inTop+rows < len(c.lines) {
		a.put(maxX-2, composer+rows-1, maxX, "↓", a.th.accent)
	}
	if len(c.input) == 0 {
		a.put(r.x+chatGutter, composer, maxX, composerHint(c), a.th.muted)
	}
	// A click puts the cursor where it lands, a drag selects, and two clicks select a word, three all.
	at := func(x, y int) int {
		i := max(0, min(len(c.lines)-1, c.inTop+y-composer))
		if y < composer && c.inTop > 0 { // Dragged above: the lines scroll down to it.
			c.inTop--
		}
		return c.posAt(c.lines[i], x-r.x-chatGutter)
	}
	a.hits = append(a.hits, hit{area: rect{r.x, composer - 1, r.w, rows + 1}, click: func(x, y int, _ tcell.ModMask) {
		a.tabFocused, a.sessions.inDrawer = true, false
		if y < composer {
			return
		}
		c.cursor = at(x, y)
		c.anchor, c.selecting = c.cursor, false
		switch a.mouse.clicks {
		case 2:
			c.selectWord()
		case 3:
			c.anchor, c.cursor, c.selecting = 0, len(c.input), len(c.input) > 0
		}
	}, drag: func(x, y int) {
		c.cursor = at(x, y)
		c.selecting = c.cursor != c.anchor
	}})
	if focused && a.overlayFree() {
		l := c.lines[cur]
		a.screen.ShowCursor(r.x+chatGutter+runewidth.StringWidth(strings.ReplaceAll(string(c.input[l.from:c.cursor]), "\n", "")), composer+cur-c.inTop)
	}
	if c.statsOpen && barY > r.y {
		a.drawUsageStats(e, rect{r.x, r.y, r.w, barY - r.y}, barY)
	}
	a.drawChatStatus(c, rect{r.x, status, r.w, 1})
}

// place works out the first line to show, of total, in h rows. Following the end, new text scrolls
// in; scrolled up, what's on screen stays put while new text arrives below it.
func (c *chat) place(total, h int) (first int) {
	if c.scroll > 0 {
		c.scroll += total - c.total
	}
	c.total, c.page = total, h
	c.scroll = max(0, min(c.scroll, total-h))
	return max(0, total-h-c.scroll)
}

// drawChatStatus is the line under the composer: the model on its own, then the mode, effort, how
// full the context is and the cost, and on the right the keys that change them.
func (a *app) drawChatStatus(c *chat, r rect) {
	maxX := r.x + r.w
	tool := "Claude Code"
	if e := a.threadOf(c); e != nil {
		tool = e.Harness
	}
	// The model and the effort are always said, the tool's defaults too, so it's clear what's working.
	model := either(r.w < 60, " ", " ✻ ") + either(c.model == "", tool+" · default model", a.modelLabel(tool, c.model)) + " "
	x := a.put(r.x+1, r.y, maxX, model, a.pill("purple"))
	a.hits = append(a.hits, hit{area: rect{r.x + 1, r.y, x - r.x - 1, 1}, click: func(int, int, tcell.ModMask) { a.chooseModel() }})
	label, colour := modeBadge(c.mode)
	if r.w < 60 { // Narrow: the mode's short name, so the numbers after it still fit.
		label = c.mode
	}
	mx := x + 1
	switch {
	case colour == "" && r.w < 60: // Narrow, the plain default mode gives its room to the effort.
	case colour == "":
		x = a.put(x+1, r.y, maxX, label, a.th.muted)
	default:
		x = a.put(x+1, r.y, maxX, " "+label+" ", a.pill(colour))
	}
	a.hits = append(a.hits, hit{area: rect{mx, r.y, x - mx, 1}, click: func(int, int, tcell.ModMask) { a.chooseMode() }})
	ex := x
	x = a.put(x, r.y, maxX, either(colour == "" && r.w < 60, "· ", " · "), a.th.muted) // Right after the model's pill, its own space is enough.
	x = a.put(x, r.y, maxX, either(c.effort == "", "default", c.effort)+" effort", pick(c.effort == "", a.th.muted, a.th.accent))
	a.hits = append(a.hits, hit{area: rect{ex, r.y, x - ex, 1}, click: func(int, int, tcell.ModMask) { a.chooseEffort() }})
	hints := fitHints("/model /effort   Shift+Tab mode   Ctrl+O tool output   ◆ menu: undo", maxX-x-4)
	a.put(maxX-1-runewidth.StringWidth(hints), r.y, maxX, hints, a.th.muted)
}

// drawChatLines draws chat lines from the one at first, as many as fit in area.
func (a *app) drawChatLines(lines []chatLine, area rect, first int) {
	maxX := area.x + area.w
	shades := !a.lowColour()
	for i := 0; i < area.h && first+i < len(lines); i++ {
		l := lines[first+i]
		y := area.y + i
		on := func(st tcell.Style) tcell.Style { return st }
		if l.fill != tcell.ColorDefault && shades {
			on = func(st tcell.Style) tcell.Style { return st.Background(l.fill) }
			from, to := area.x, maxX
			if l.inset {
				from, to = area.x+chatGutter-1, maxX-1
			}
			for x := from; x < to; x++ {
				a.screen.SetContent(x, y, ' ', nil, on(a.th.primary))
			}
		}
		a.put(area.x+1, y, area.x+chatGutter, l.mark, on(l.markStyle))
		textMax := maxX - 1
		if l.right != "" {
			rx := maxX - 1 - runewidth.StringWidth(l.right)
			a.put(rx, y, maxX, l.right, on(l.rightStyle))
			textMax = rx - 2
		}
		x := area.x + chatGutter
		if l.styles != nil {
			for j, ch := range []rune(l.text) {
				if x >= textMax {
					break
				}
				style := l.style
				if j < len(l.styles) {
					style = l.styles[j]
				}
				a.screen.SetContent(x, y, ch, nil, on(style))
				x += max(1, runewidth.RuneWidth(ch))
			}
		} else if l.classes == nil {
			a.put(x, y, textMax, l.text, on(l.style))
		} else {
			for j, ch := range []rune(l.text) {
				if x >= textMax {
					break
				}
				style := l.style
				if j < len(l.classes) && l.classes[j] != syntax.None {
					style = a.cellStyle(editor.Cell{}, l.classes[j])
				}
				a.screen.SetContent(x, y, ch, nil, on(style))
				x += max(1, runewidth.RuneWidth(ch))
			}
		}
		if l.click != nil {
			click := l.click
			a.hits = append(a.hits, hit{area: rect{area.x, y, area.w, 1}, click: func(int, int, tcell.ModMask) { click() }})
		}
	}
}

// composerHint is what the empty composer says.
func composerHint(c *chat) string {
	switch it := c.pendingApproval(); {
	case it == nil:
		return "Ask, @ for a file, / for a command"
	case it.questions != nil:
		return "A number answers, n declines"
	}
	return "y allows, a always, n denies"
}

// tokens is a count as 200K or 1M.
func tokens(n int) string {
	if n >= 1000000 {
		return fmt.Sprintf("%dM", n/1000000)
	}
	return fmt.Sprintf("%dK", n/1000)
}

func oneLine(s string) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	if r := []rune(s); len(r) > 70 {
		s = string(r[:70]) + "…"
	}
	return s
}
