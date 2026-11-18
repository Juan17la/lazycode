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
	drv              *agent.Claude
	items            []*chatItem
	live             string // Text arriving, before its block ends.
	busy             bool
	model, mode      string
	effort           string
	models, commands []string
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
	turn    int      // Messages sent, so the turn an edit is in.
	prompts []string // Each turn's message.
	changed []*changedFile
	todos   []todo
	diff    *diffView
	told    string // Said to the tool with the next message, such as that a turn was undone.
}

// native reports whether a thread is shown as a chat: Claude Code's, unless it was opened in its screen.
func (a *app) native(e *sessionEntry) bool { return e.Harness == "Claude Code" && !e.Terminal }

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
	e.chat = c
	if !a.runChat(e, h, from) {
		e.chat = nil
		return false
	}
	a.enterOrchestrator()
	e.status, e.Used = session.Running, time.Now()
	a.sessions.cur, a.sessions.past = e, nil
	a.tabFocused = true
	return true
}

// runChat starts the tool behind a chat. Events from a tool that's since been replaced are dropped.
func (a *app) runChat(e *sessionEntry, h session.Harness, from string) bool {
	c := e.chat
	id, resume := e.ID, claudeSaved(e.ID) != ""
	if from != "" {
		id, resume = from, true
	}
	args := agent.ClaudeArgs(h.Command, id, resume, c.mode, c.model, c.effort)
	if from != "" {
		args = append(args, "--fork-session", "--session-id", e.ID)
	}
	var drv *agent.Claude
	started := make(chan struct{})
	drv, err := agent.StartClaude(e.Dir, args, term.ToolEnv(os.Environ()), func(ev agent.Event) {
		<-started
		a.post(func() {
			if e.chat == c && c.drv == drv {
				a.chatEvent(e, ev)
			}
		})
	})
	if err != nil {
		a.message = h.Name + " didn't start: " + err.Error()
		return false
	}
	c.drv = drv
	close(started)
	return true
}

// chatEvent applies what the tool did.
func (a *app) chatEvent(e *sessionEntry, ev agent.Event) {
	c := e.chat
	add := func(it *chatItem) { c.items = append(c.items, it) }
	viewing := a.aiMode && a.sessions.cur == e
	switch ev.Kind {
	case agent.Init:
		if len(ev.Models) > 0 {
			c.models = ev.Models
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
	case agent.ToolResult:
		for _, it := range slices.Backward(c.items) {
			if it.kind == ciTool && it.id == ev.ID {
				it.result, it.failed, it.done = ev.Text, ev.IsError, true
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
		e.status = session.Attention
		if !viewing {
			a.sessions.send(e.Name, pick(it.questions != nil, "Claude Code has a question", ev.Tool+" is asking to run"))
		}
	case agent.UserEcho:
		add(&chatItem{kind: ciNote, text: ev.Text})
	case agent.Usage:
		c.context = ev.Context
	case agent.Mode:
		c.mode, e.Mode = ev.Mode, ev.Mode
		a.saveSessions()
	case agent.Done:
		c.busy, c.live = false, ""
		c.cost = ev.Cost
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
		add(&chatItem{kind: ciError, text: "Claude Code stopped. " + either(ev.Text == "", "", ev.Text+" ") + "Enter in the sidebar starts it again."})
	}
}

// sendChat sends what's typed, or queues it while a turn is running.
func (a *app) sendChat(c *chat, text string) {
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	c.sent, c.sentAt = append(c.sent, text), len(c.sent)+1
	c.scroll = 0
	if c.drv == nil {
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
	c.items = append(c.items, &chatItem{kind: ciUser, text: text})
	c.busy = true
	c.turn++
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
	switch name {
	case "esc":
		switch {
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
		if len(c.suggest) > 0 {
			c.accept()
			return
		}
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
		if c.cursor > 0 {
			c.input = slices.Delete(c.input, c.cursor-1, c.cursor)
			c.cursor--
		}
	case "delete":
		if c.cursor < len(c.input) {
			c.input = slices.Delete(c.input, c.cursor, c.cursor+1)
		}
	case "left":
		c.cursor = max(0, c.cursor-1)
	case "right":
		c.cursor = min(len(c.input), c.cursor+1)
	case "home", "ctrl+a":
		c.cursor = 0
	case "end", "ctrl+e":
		c.cursor = len(c.input)
	case "ctrl+u":
		c.input, c.cursor = nil, 0
	case "up", "down":
		if len(c.suggest) > 0 {
			c.suggestAt = (c.suggestAt + pick(name == "up", len(c.suggest)-1, 1)) % len(c.suggest)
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
		for _, cmd := range c.commands {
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
		a.message = "Open a Claude Code chat in Orchestrator first."
		return
	}
	a.switcher = &switcher{title: "Permission mode", labels: modes, pick: func(i int) { a.setMode(e, modes[i]) }}
}

func (a *app) chooseModel() {
	e, c := a.sessions.cur, a.curChat()
	if c == nil {
		a.message = "Open a Claude Code chat in Orchestrator first."
		return
	}
	if len(c.models) == 0 {
		a.message = "Claude Code hasn't said which models it has yet."
		return
	}
	a.switcher = &switcher{title: "Model", labels: c.models, pick: func(i int) {
		c.model, e.Model = c.models[i], c.models[i]
		if c.drv != nil {
			c.drv.SetModel(c.models[i])
		}
		a.saveSessions()
	}}
}

func (a *app) chooseEffort() {
	e, c := a.sessions.cur, a.curChat()
	if c == nil {
		a.message = "Open a Claude Code chat in Orchestrator first."
		return
	}
	labels := slices.Clone(efforts)
	labels[0] = "The tool's default"
	a.switcher = &switcher{title: "Effort", labels: labels, pick: func(i int) {
		if c.busy {
			a.message = "Effort changes once this turn ends."
			return
		}
		c.effort, e.Effort = efforts[i], efforts[i]
		a.saveSessions()
		a.restartChat(e) // Only a new start takes it.
	}}
}

// toggleTerminal opens the shown thread in the tool's own screen, or back as a chat, on the same chat.
func (a *app) toggleTerminal() {
	e := a.sessions.cur
	if e == nil || !a.aiMode || e.Harness != "Claude Code" {
		a.message = "Only Claude Code threads open as a chat."
		return
	}
	if e.chat != nil && e.chat.busy {
		a.message = "Wait for the turn to end, or interrupt it, first."
		return
	}
	e.stopChat()
	if e.tab != nil {
		if st, p := a.findTab(e.tab); st != nil {
			a.removeTab(st, p, e.tab)
		}
	}
	e.Terminal = !e.Terminal
	a.saveSessions()
	a.openEntry(e)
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
			text := pick(it.open || c.expandAll, "▾ ", "▸ ") + it.tool
			if in := oneLine(it.input); in != "" {
				text += "  " + in
			}
			out = append(out, chatLine{text: text, style: pick(it.failed, a.th.err, a.th.muted), right: mark, rightStyle: markStyle,
				click: func() { it.open = !it.open }})
			if (it.open || c.expandAll) && it.result != "" { // Output reads as code, on code's shade.
				lines := strings.Split(strings.TrimRight(it.result, "\n"), "\n")
				out = append(out, chatLine{fill: a.th.code, inset: true})
				for i, line := range lines {
					if i == 20 {
						out = append(out, chatLine{text: fmt.Sprintf(" … %d more lines", len(lines)-20), style: a.th.muted, fill: a.th.code, inset: true})
						break
					}
					out = append(out, chatLine{text: " " + line, style: a.th.primary, fill: a.th.code, inset: true})
				}
				out = append(out, chatLine{fill: a.th.code, inset: true})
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
			add("", "◆ "+it.tool+" asks to run: "+it.input, a.th.icon["yellow"].Bold(true))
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
		for i, line := range strings.Split(c.live, "\n") {
			for j, part := range wrapText(line, width) {
				out = append(out, chatLine{mark: pick(i == 0 && j == 0, "●", ""), markStyle: a.th.accent, text: part, style: a.th.primary})
			}
		}
	}
	return out
}

// markdown draws an answer: headings stand out, and fenced code is highlighted by its language.
func (a *app) markdown(it *chatItem, width int) []chatLine {
	lines := strings.Split(it.text, "\n")
	if it.code == nil {
		it.code = make([][]syntax.Class, len(lines))
		for i := 0; i < len(lines); i++ {
			lang, ok := strings.CutPrefix(strings.TrimSpace(lines[i]), "```")
			if !ok {
				continue
			}
			end := i + 1
			for end < len(lines) && !strings.HasPrefix(strings.TrimSpace(lines[end]), "```") {
				end++
			}
			if l := syntax.ForPath("x." + strings.TrimSpace(lang)); l != nil && lang != "" {
				if hl, err := syntax.NewHighlighter(l); err == nil {
					src := strings.Join(lines[i+1:end], "\n")
					spans, _ := hl.Update([]byte(src))
					hl.Close()
					cur := syntax.NewCursor(spans)
					offset := 0
					for j := i + 1; j < end; j++ {
						var classes []syntax.Class
						for _, r := range lines[j] {
							classes = append(classes, cur.At(offset))
							offset += len(string(r))
						}
						offset++ // The line break.
						it.code[j] = classes
					}
				}
			}
			i = end
		}
	}
	var out []chatLine
	inCode := false
	first := true
	for i, line := range lines {
		at := len(out)
		trimmed := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(trimmed, "```"): // The fence becomes the block's top, with its language, and its bottom.
			inCode = !inCode
			out = append(out, chatLine{text: pick(inCode, " "+strings.TrimSpace(strings.TrimPrefix(trimmed, "```")), ""), style: a.th.muted, fill: a.th.code, inset: true})
		case inCode:
			var classes []syntax.Class
			if it.code[i] != nil {
				classes = append([]syntax.Class{syntax.None}, it.code[i]...)
			}
			out = append(out, chatLine{text: " " + line, style: a.th.primary, classes: classes, fill: a.th.code, inset: true})
		case strings.HasPrefix(trimmed, "#"):
			out = append(out, chatLine{text: strings.TrimLeft(trimmed, "# "), style: a.th.accent})
		default:
			for _, part := range wrapText(line, width) {
				out = append(out, chatLine{text: part, style: a.th.primary})
			}
		}
		if first && len(out) > at {
			out[at].mark, out[at].markStyle, first = "●", a.th.accent, false
		}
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
	inputLines := wrapText(strings.ReplaceAll(string(c.input), "\n", " ⏎ "), max(1, r.w-chatGutter-1))
	if len(inputLines) > 6 {
		inputLines = inputLines[len(inputLines)-6:]
	}
	composer := status - len(inputLines)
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

	// The composer.
	for i, line := range inputLines {
		a.put(r.x+1, composer+i, r.x+chatGutter, pick(i == 0, "❯", ""), pick(focused, a.th.accent, a.th.muted))
		a.put(r.x+chatGutter, composer+i, maxX, line, a.th.primary)
	}
	if len(c.input) == 0 {
		a.put(r.x+chatGutter, composer, maxX, composerHint(c), a.th.muted)
	}
	a.hits = append(a.hits, hit{area: rect{r.x, composer - 1, r.w, len(inputLines) + 1}, click: func(int, int, tcell.ModMask) { a.tabFocused, a.sessions.inDrawer = true, false }})
	if focused && a.overlayFree() {
		before := strings.ReplaceAll(string(c.input[:c.cursor]), "\n", " ⏎ ")
		w := runewidth.StringWidth(before)
		width := max(1, r.w-chatGutter-1)
		row := min(len(inputLines)-1, w/width)
		a.screen.ShowCursor(r.x+chatGutter+w-row*width, composer+row)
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
	model := " ✻ " + either(c.model == "", "Claude Code", c.model) + " "
	x := a.put(r.x+1, r.y, maxX, model, a.pill("purple"))
	a.hits = append(a.hits, hit{area: rect{r.x + 1, r.y, x - r.x - 1, 1}, click: func(int, int, tcell.ModMask) { a.chooseModel() }})
	label, colour := modeBadge(c.mode)
	if r.w < 60 { // Narrow: the mode's short name, so the numbers after it still fit.
		label = c.mode
	}
	mx := x + 1
	if colour == "" {
		x = a.put(x+1, r.y, maxX, label, a.th.muted)
	} else {
		x = a.put(x+1, r.y, maxX, " "+label+" ", a.pill(colour))
	}
	a.hits = append(a.hits, hit{area: rect{mx, r.y, x - mx, 1}, click: func(int, int, tcell.ModMask) { a.chooseMode() }})
	if c.effort != "" {
		x = a.put(x, r.y, maxX, " · "+c.effort+" effort", a.th.muted)
	}
	if c.context > 0 {
		window := max(c.window, 200000)
		used := min(100, c.context*100/window)
		x = a.put(x, r.y, maxX, " · ", a.th.muted)
		wide := r.w >= 80 // A narrow line keeps the numbers and drops the meter and words.
		if wide {
			const cells = 8
			full := (used*cells + 50) / 100
			meter := pick(used < 60, a.th.icon["green"], pick(used < 85, a.th.icon["yellow"], a.th.icon["red"]))
			x = a.put(x, r.y, maxX, strings.Repeat("━", full), meter)
			x = a.put(x, r.y, maxX, strings.Repeat("─", cells-full)+" ", a.th.muted)
		}
		x = a.put(x, r.y, maxX, fmt.Sprintf("%d%% of %s", used, tokens(window))+pick(wide, " context", ""), a.th.muted)
	}
	if c.cost > 0 {
		x = a.put(x, r.y, maxX, fmt.Sprintf(" · $%.2f", c.cost), a.th.muted)
	}
	hints := fitHints("Shift+Tab mode   Ctrl+O tool output   ◆ menu: model, effort, undo", maxX-x-4)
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
		if l.classes == nil {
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
