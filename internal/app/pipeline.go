package app

import (
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/Juan17la/lazycode/internal/keymap"
	"github.com/Juan17la/lazycode/internal/project"
	"github.com/Juan17la/lazycode/internal/session"
	"github.com/gdamore/tcell/v2"
	"github.com/mattn/go-runewidth"
)

// Pipelines: one prompt goes through a row of Claude Code agents, Plan, Implement, Test, Document and
// Report, and the user decides between them. Every agent is a native thread (O3), so its chat,
// approvals and changes are where they always are. The pipeline only sends the messages, waits for
// the turns to end, and draws the flow.
//
// ponytail: the agents of a stage share one folder, and the plan splits their work by file. A
// worktree per agent (O5) is the upgrade if they step on each other. A pipeline isn't saved: its
// threads are, and a new pipeline starts from the same settings.

// The stages, in order.
const (
	stPlan = iota
	stImpl
	stTest
	stDocs
	stReport
)

// What a pipeline is doing.
const (
	pipeSetup    = iota // Being set up.
	pipeRunning         // Stage run is working.
	pipeDeciding        // Waiting for the user after stage run.
	pipeDone
	pipeStopped
)

// maxAgents is the most agents a stage has.
const maxAgents = 5

type pipeStage struct {
	name, icon string
	count      int
	min        int
	rules      string // The prompt, for Plan. The constraints, for the others.
	agents     []*sessionEntry
}

type pipeline struct {
	dir     string
	mode    string // The agents' permission mode.
	stages  [5]*pipeStage
	state   int
	run     int // The stage working, or the last one that did.
	busy    map[*sessionEntry]bool
	sel, ag int // The stage and agent the keys are on.
	scroll  int // Of the text under the flow.
	plan    string
	built   string
	tests   string
	docs    string
	failed  int // Test agents whose verdict wasn't PASS.
}

func newPipeline(dir string) *pipeline {
	return &pipeline{dir: dir, mode: "acceptEdits", busy: map[*sessionEntry]bool{}, stages: [5]*pipeStage{
		{name: "Plan", icon: "◇", count: 1, min: 1},
		{name: "Implement", icon: "⚒", count: 1, min: 1},
		{name: "Test", icon: "⚗", count: 1, min: 1},
		{name: "Document", icon: "✎", count: 1, min: 0},
		{name: "Report", icon: "≡", count: 1, min: 1},
	}}
}

// pipeOn reports whether the pipeline fills Orchestrator's main area: it does when no thread is open.
func (a *app) pipeOn() bool {
	return a.aiMode && a.pipe != nil && a.sessions.cur == nil && a.sessions.past == nil
}

// showPipeline is the ◆ menu's Pipeline: it shows the pipeline, setting one up if there's none.
func (a *app) showPipeline() {
	a.enterOrchestrator()
	if a.pipe == nil {
		a.pipe = newPipeline(a.dirPath())
	}
	a.sessions.cur, a.sessions.past = nil, nil
	a.tabFocused = true
}

// renewPipeline sets up a new pipeline with the last one's settings.
func (a *app) renewPipeline() {
	old := a.pipe
	a.pipe = newPipeline(a.dirPath())
	for i, st := range a.pipe.stages {
		st.count, st.rules = old.stages[i].count, old.stages[i].rules
	}
	a.pipe.mode = old.mode
}

// Running.

func (a *app) startPipeline() {
	p := a.pipe
	if strings.TrimSpace(p.stages[stPlan].rules) == "" {
		a.message = "Give Plan the prompt first: Enter on it."
		return
	}
	h, ok := a.harness("Claude Code")
	if !ok {
		a.message = "Pipelines need Claude Code in the tool list."
		return
	}
	if _, err := exec.LookPath(h.Command); err != nil {
		a.message = "Claude Code isn't installed: can't find " + h.Command
		return
	}
	a.pipePlan("")
}

// pipeSend sends each agent of a stage its message, starting the agents the first time.
func (a *app) pipeSend(stage int, msg func(k int, first bool) string) {
	p := a.pipe
	st := p.stages[stage]
	p.state, p.run, p.sel, p.ag, p.scroll = pipeRunning, stage, stage, 0, 0
	for k := range st.count {
		first := k >= len(st.agents)
		if first {
			e := a.pipeAgent(st, k)
			if e == nil {
				a.pipeStop()
				return
			}
			st.agents = append(st.agents, e)
		}
		e := st.agents[k]
		if e.chat == nil && !a.pipeWake(e) {
			a.pipeStop()
			return
		}
		p.busy[e] = true
		a.sendChat(e.chat, msg(k, first))
	}
}

// pipeAgent starts a thread for a stage's agent, leaving the pipeline shown.
func (a *app) pipeAgent(st *pipeStage, k int) *sessionEntry {
	name := "Pipeline " + st.name
	if st.count > 1 {
		name += fmt.Sprintf(" %d", k+1)
	}
	id, err := session.NewID()
	if err != nil {
		a.message = err.Error()
		return nil
	}
	e := &sessionEntry{}
	e.ID, e.Name, e.Harness, e.Dir, e.Created, e.Mode = id, name, "Claude Code", a.pipe.dir, time.Now(), a.pipe.mode
	if !a.pipeWake(e) {
		return nil
	}
	a.sessions.entries = append(a.sessions.entries, e)
	a.saveSessions()
	return e
}

// pipeWake starts an agent's tool without opening its thread.
func (a *app) pipeWake(e *sessionEntry) bool {
	h, ok := a.harness(e.Harness)
	if !ok {
		a.message = "Pipelines need Claude Code in the tool list."
		return false
	}
	cur, past, focused := a.sessions.cur, a.sessions.past, a.tabFocused
	started := a.startChat(e, h, "")
	a.sessions.cur, a.sessions.past, a.tabFocused = cur, past, focused
	return started
}

// pipeDone is told when a thread's turn ends. It reports whether the thread is a pipeline agent that
// was working for it.
func (a *app) pipeDone(e *sessionEntry) bool {
	p := a.pipe
	if p == nil || !p.busy[e] {
		return false
	}
	delete(p.busy, e)
	if len(p.busy) == 0 && p.state == pipeRunning {
		a.pipeNext()
	}
	return true
}

// pipeNext goes on once every agent of the working stage has answered.
func (a *app) pipeNext() {
	p := a.pipe
	st := p.stages[p.run]
	switch p.run {
	case stPlan:
		p.plan = replies(st)
		a.pipeDecide()
	case stImpl:
		p.built = replies(st)
		a.pipeTest()
	case stTest:
		p.tests, p.failed = replies(st), 0
		for _, e := range st.agents[:st.count] {
			if !passed(lastReply(e.chat)) {
				p.failed++
			}
		}
		if p.failed == 0 && p.stages[stDocs].count > 0 {
			a.pipeDocs()
			return
		}
		a.pipeDecide()
	case stDocs:
		p.docs = replies(st)
		a.pipeDecide()
	case stReport:
		p.state = pipeDone
		p.sel, p.ag = stReport, 0
		a.pipeTell("The pipeline's report is ready.")
	}
}

// pipeDecide asks the user what's next, after the plan, failed tests, or the finished work. Esc
// leaves it for later, and d in the pipeline asks again.
func (a *app) pipeDecide() {
	p := a.pipe
	p.state = pipeDeciding
	later := choice{'l', "Later", func() { a.message = "d in the pipeline decides." }}
	stop := choice{'s', "Stop", a.pipeStop}
	note := func(label string, then func(string)) choice {
		return choice{'n', label, func() { a.ask1Line("Note for the agents:", "", then) }}
	}
	switch {
	case p.run == stPlan:
		a.pipeTell("The plan is ready for you.")
		a.ask("The plan is ready: Enter on Plan reads it. Go on?",
			choice{'a', "Approve", func() { a.pipeImpl("") }},
			choice{'r', "Re-roll", func() { a.pipePlan("") }},
			note("Re-roll with a note…", a.pipePlan), stop, later)
	case p.failed > 0:
		a.pipeTell("The tests failed.")
		a.ask(fmt.Sprintf("%d of %d test agents found problems. Send their reports back to Implement?", p.failed, p.stages[stTest].count),
			choice{'c', "Correct", func() { a.pipeImpl("The tests failed. Fix what they found:\n\n" + p.tests) }},
			stop, later)
	default:
		a.pipeTell("The work is ready for your review.")
		a.ask("Built, tested"+either(p.stages[stDocs].count > 0, " and documented", "")+". Approve it for the report?",
			choice{'a', "Approve", a.pipeReport},
			choice{'r', "Re-roll", func() { a.pipeImpl("Improve the implementation where you can.") }},
			note("Re-roll with a note…", a.pipeImpl), stop, later)
	}
}

// pipeTell notifies, unless the pipeline is being looked at.
func (a *app) pipeTell(text string) {
	if !a.pipeOn() || !a.tabFocused {
		a.sessions.send("Pipeline", text)
	}
}

func (a *app) pipeStop() {
	p := a.pipe
	for e := range p.busy {
		if e.chat != nil {
			a.interrupt(e.chat)
		}
	}
	clear(p.busy)
	p.state = pipeStopped
	a.message = "The pipeline stopped. Its threads are still in the sidebar."
}

// The stages' messages. Each agent gets the whole brief the first time, and what changed after.

func (a *app) pipePlan(note string) {
	p := a.pipe
	n := p.stages[stImpl].count
	a.pipeSend(stPlan, func(_ int, first bool) string {
		if !first {
			return "Plan it again, differently, with the same headings." + noted(note)
		}
		return "You are the planning agent of a pipeline. Don't change any files: read what you need, then write a plan.\n\n" +
			"The task: " + p.stages[stPlan].rules + "\n\n" +
			fmt.Sprintf("%d implementation agent(s) will work on it at the same time, in this folder. Split the work into %d part(s) that touch different files where you can, each under a heading \"## Part k\".", n, n) +
			rules("The implementation must follow these rules", p.stages[stImpl].rules) + noted(note)
	})
}

func (a *app) pipeImpl(note string) {
	p := a.pipe
	n := p.stages[stImpl].count
	a.pipeSend(stImpl, func(k int, first bool) string {
		if !first {
			return "Another round on your part:\n\n" + note + "\n\nWhen you're done, sum up what you changed in a few lines."
		}
		return fmt.Sprintf("You are implementation agent %d of %d in a pipeline. The others work in this folder at the same time, so change only what your part needs.\n\n", k+1, n) +
			"The task: " + p.stages[stPlan].rules + "\n\nThe plan:\n\n" + p.plan + "\n\n" +
			fmt.Sprintf("Your part is \"Part %d\". If the plan has no parts, take the %d%s share of it.", k+1, k+1, ordinal(k+1)) +
			rules("Rules", p.stages[stImpl].rules) + noted(note) +
			"\n\nWhen you're done, sum up what you changed in a few lines."
	})
}

func (a *app) pipeTest() {
	p := a.pipe
	n := p.stages[stTest].count
	a.pipeSend(stTest, func(k int, first bool) string {
		end := "\n\nEnd your reply with what failed, if anything, and then a last line that is exactly VERDICT: PASS or VERDICT: FAIL."
		if !first {
			return "The implementation changed. Test it again. What the implementation agents did:\n\n" + p.built + end
		}
		return fmt.Sprintf("You are test agent %d of %d in a pipeline. Don't change the project's code: test it. You may add test files.\n\n", k+1, n) +
			"The task: " + p.stages[stPlan].rules + "\n\nWhat the implementation agents did:\n\n" + p.built +
			rules(fmt.Sprintf("Checks to make. If there are several, share them with the other test agents: take the %d%s, then every %d%s after it", k+1, ordinal(k+1), n, ordinal(n)), p.stages[stTest].rules) + end
	})
}

func (a *app) pipeDocs() {
	p := a.pipe
	n := p.stages[stDocs].count
	a.pipeSend(stDocs, func(k int, first bool) string {
		if !first {
			return "The implementation changed. Bring your documentation up to date. What changed:\n\n" + p.built
		}
		return fmt.Sprintf("You are documentation agent %d of %d in a pipeline. Document what was built; change no code.\n\n", k+1, n) +
			"The task: " + p.stages[stPlan].rules + "\n\nThe plan:\n\n" + p.plan + "\n\nWhat was built:\n\n" + p.built + "\n\nThe tests:\n\n" + p.tests +
			rules("Rules", p.stages[stDocs].rules) + "\n\nWhen you're done, list the files you wrote."
	})
}

func (a *app) pipeReport() {
	p := a.pipe
	a.pipeSend(stReport, func(int, bool) string {
		return "You are the reporting agent of a pipeline. Change no files. Write the final report for the user: what was asked, the plan, what changed and where, the test results, the documentation, and anything left open.\n\n" +
			"The task: " + p.stages[stPlan].rules + "\n\nThe plan:\n\n" + p.plan + "\n\nWhat was built:\n\n" + p.built +
			"\n\nThe tests:\n\n" + p.tests + "\n\nThe documentation:\n\n" + either(p.docs == "", "(none)", p.docs) +
			rules("Rules", p.stages[stReport].rules)
	})
}

func rules(label, text string) string {
	if strings.TrimSpace(text) == "" {
		return ""
	}
	return "\n\n" + label + ": " + text
}

func noted(note string) string { return either(note == "", "", "\n\nThe user adds: "+note) }

func ordinal(n int) string {
	switch {
	case n%100 >= 11 && n%100 <= 13:
		return "th"
	case n%10 == 1:
		return "st"
	case n%10 == 2:
		return "nd"
	case n%10 == 3:
		return "rd"
	}
	return "th"
}

// lastReply is the last thing the agent said in its last turn.
func lastReply(c *chat) string {
	if c == nil {
		return ""
	}
	for _, it := range slices.Backward(c.items) {
		switch it.kind {
		case ciUser:
			return ""
		case ciText:
			return it.text
		case ciError:
			return "Error: " + it.text
		}
	}
	return ""
}

// replies is what a stage's agents said, one after the other.
func replies(st *pipeStage) string {
	if len(st.agents) == 1 {
		return lastReply(st.agents[0].chat)
	}
	var out []string
	for _, e := range st.agents[:st.count] {
		out = append(out, "### "+e.Name+"\n\n"+lastReply(e.chat))
	}
	return strings.Join(out, "\n\n")
}

// passed reads a test agent's verdict, from its last line.
func passed(reply string) bool {
	lines := strings.Split(strings.TrimSpace(reply), "\n")
	last := strings.ToUpper(strings.Trim(lines[len(lines)-1], " *_`#>"))
	return strings.HasPrefix(last, "VERDICT: PASS")
}

// Keys.

func (a *app) pipeKey(ev *tcell.EventKey) {
	p := a.pipe
	name := keymap.Name(ev)
	if strings.HasPrefix(name, "alt+") {
		if action := a.keys.Lookup(keymap.Global, name); action != "" {
			a.do(action)
		}
		return
	}
	st := p.stages[p.sel]
	setup := p.state == pipeSetup
	switch name {
	case "esc":
		a.tabFocused = false
	case "left", "right":
		p.sel = max(0, min(stReport, p.sel+pick(name == "left", -1, 1)))
		p.ag, p.scroll = 0, 0
	case "up", "down":
		p.ag = max(0, min(max(0, st.count-1), p.ag+pick(name == "up", -1, 1)))
		p.scroll = 0
	case "pgup", "pgdn":
		p.scroll = max(0, p.scroll+pick(name == "pgup", -10, 10))
	case "enter":
		switch {
		case setup:
			label := either(p.sel == stPlan, "The prompt, for Plan:", st.name+"'s rules (optional):")
			a.ask1Line(label, st.rules, func(text string) { st.rules = text })
		case p.ag < len(st.agents):
			a.openEntry(st.agents[p.ag])
		default:
			a.message = "That agent hasn't started yet."
		}
	case "+", "=", "-":
		if !setup {
			a.message = "The number of agents is set before the pipeline runs."
			return
		}
		if p.sel == stPlan || p.sel == stReport {
			a.message = st.name + " has one agent."
			return
		}
		st.count = max(st.min, min(maxAgents, st.count+pick(name == "-", -1, 1)))
		p.ag = min(p.ag, max(0, st.count-1))
	case "m":
		if setup {
			p.mode = modes[(slices.Index(modes, p.mode)+1)%len(modes)]
		}
	case "r":
		if setup {
			a.startPipeline()
		}
	case "d":
		if p.state == pipeDeciding {
			a.pipeDecide()
		}
	case "x":
		if p.state == pipeRunning || p.state == pipeDeciding {
			a.ask("Stop the pipeline? Its agents are interrupted, and their threads stay.",
				choice{'y', "Stop", a.pipeStop}, choice{'n', "Cancel", func() {}})
		}
	case "n":
		if p.state == pipeDone || p.state == pipeStopped {
			a.renewPipeline()
		}
	}
}

// Drawing.

// hint says what the keys do now.
func (p *pipeline) hint() (string, string) {
	switch p.state {
	case pipeSetup:
		return "Setting up in " + project.Collapse(p.dir),
			"←→ stage  Enter edit " + either(p.sel == stPlan, "prompt", "rules") + "  +/- agents  m mode (" + p.mode + ")  r run"
	case pipeRunning:
		return "Working: " + p.stages[p.run].name, "←→↑↓ agent  Enter opens its thread  x stop"
	case pipeDeciding:
		return "Waiting for you", "d decide  Enter opens an agent's thread  x stop"
	case pipeDone:
		return "Done", "Enter on Report opens it  n new pipeline"
	}
	return "Stopped", "Enter opens an agent's thread  n new pipeline"
}

// drawPipe draws the pipeline in the main area: the title, the flow, and the selected stage's or
// agent's text.
func (a *app) drawPipe(r rect) {
	p := a.pipe
	maxX := r.x + r.w
	status, keys := p.hint()
	x := a.put(r.x+1, r.y, maxX, "⛓ Pipeline", a.th.primary.Bold(true))
	a.put(x+2, r.y, maxX, status, pick(p.state == pipeDeciding, a.th.success, a.th.muted))
	a.fillBorder(rect{r.x, r.y + 1, r.w, 1}, a.th.border)

	gap := pick(r.w >= 80, 5, 3)
	colW := max(7, min(20, (r.w-2-4*gap)/5))
	most := 1
	for _, st := range p.stages {
		most = max(most, st.count)
	}
	top := r.y + 3
	var mids [5][]int
	for i, st := range p.stages {
		cx := r.x + 1 + i*(colW+gap)
		head := st.icon + " " + st.name
		if st.count > 1 {
			head += fmt.Sprintf(" ×%d", st.count)
		}
		a.put(cx, r.y+2, cx+colW, runewidth.Truncate(head, colW, "…"), pick(i == p.sel, a.th.accent.Bold(true), a.th.primary))
		n := max(1, st.count)
		y := top + (most-n)*2
		for k := range n {
			icon, word, style := a.agentState(i, k)
			border := a.th.border
			if i == p.sel {
				border = a.th.borderFocus
			}
			title := st.name // The column's heading names the stage when the box has no room.
			switch {
			case colW < 12 && n > 1:
				title = fmt.Sprint(k + 1)
			case colW < 12:
				title = ""
			case n > 1:
				title = fmt.Sprintf("%s %d", st.name, k+1)
			}
			if i == p.sel && k == p.ag {
				style = style.Bold(true).Reverse(true)
			}
			a.pipeBox(cx, y, colW, title, icon+" "+word, border, style)
			stage, agent := i, k
			a.hits = append(a.hits, hit{area: rect{cx, y, colW, 3}, click: func(int, int, tcell.ModMask) {
				a.tabFocused = true
				p.sel, p.ag, p.scroll = stage, agent, 0
			}})
			mids[i] = append(mids[i], y+1)
			y += 4
		}
		if i > 0 {
			reached := p.state != pipeSetup && p.run >= i
			a.pipeWires(cx-gap, gap, mids[i-1], mids[i], pick(reached, a.th.accent, a.th.border))
		}
	}

	y := top + most*4
	a.put(r.x+1, y, maxX, keys, a.th.muted)
	a.fillBorder(rect{r.x, y + 1, r.w, 1}, a.th.border)
	a.pipeText(rect{r.x + 1, y + 2, r.w - 2, r.y + r.h - y - 2})
}

// agentState is how an agent box reads: its mark, a word, and their colour.
func (a *app) agentState(stage, k int) (string, string, tcell.Style) {
	p := a.pipe
	st := p.stages[stage]
	switch {
	case st.count == 0:
		return "–", "skipped", a.th.muted
	case k >= len(st.agents):
		return "○", "waiting", a.th.muted
	}
	e := st.agents[k]
	switch {
	case e.chat == nil:
		return "✗", "stopped", a.th.err
	case e.chat.pendingApproval() != nil:
		return "●", "needs you", a.th.success
	case p.busy[e] || e.chat.busy:
		return "◐", "working", a.th.accent
	case stage == stTest && passed(lastReply(e.chat)):
		return "✓", "pass", a.th.success
	case stage == stTest:
		return "✗", "fail", a.th.err
	}
	return "✓", "done", a.th.success
}

// pipeBox draws one agent: a rounded box with its name on the top line and its state inside.
func (a *app) pipeBox(x, y, w int, title, state string, border, style tcell.Style) {
	line := strings.Repeat("─", w-2)
	a.put(x, y, x+w, "╭"+line+"╮", border)
	if title != "" {
		a.put(x+2, y, x+w-1, runewidth.Truncate(" "+title+" ", w-4, "…"), border)
	}
	a.put(x, y+1, x+w, "│"+strings.Repeat(" ", w-2)+"│", border)
	a.put(x+2, y+1, x+w-1, runewidth.Truncate(state, w-3, "…"), style)
	a.put(x, y+2, x+w, "╰"+line+"╯", border)
}

// pipeWires joins one stage's boxes to the next's through a bus in the gap: from every box on the
// left to every box on the right.
func (a *app) pipeWires(x, gap int, from, to []int, style tcell.Style) {
	ys := slices.Concat(from, to)
	lo, hi := slices.Min(ys), slices.Max(ys)
	bus := x + gap/2
	for y := lo; y <= hi; y++ {
		l, r := slices.Contains(from, y), slices.Contains(to, y)
		if l {
			a.put(x, y, bus, strings.Repeat("─", bus-x), style)
		}
		if r {
			a.put(bus+1, y, x+gap, strings.Repeat("─", x+gap-bus-2)+"▶", style)
		}
		a.put(bus, y, bus+1, string(junction(y > lo, y < hi, l, r)), style)
	}
}

// junction is the box-drawing character with lines going up, down, left and right.
func junction(up, down, left, right bool) rune {
	const chars = " ╵╷│╴┘┐┤╶└┌├─┴┬┼" // Indexed by up + 2·down + 4·left + 8·right.
	i := 0
	for bit, on := range []bool{up, down, left, right} {
		if on {
			i |= 1 << bit
		}
	}
	return []rune(chars)[i]
}

// pipeText shows the selected agent's last answer, or while setting up, the stage's prompt or rules.
func (a *app) pipeText(r rect) {
	p := a.pipe
	if r.h <= 0 || r.w <= 0 {
		return
	}
	st := p.stages[p.sel]
	title, text := st.name+either(p.sel == stPlan, ": the prompt", ": rules"), st.rules
	if p.ag < len(st.agents) && p.state != pipeSetup {
		e := st.agents[p.ag]
		title, text = e.Name+": last answer", lastReply(e.chat)
		if e.chat != nil && e.chat.busy {
			text = either(e.chat.live == "", "Working…", e.chat.live)
		}
	}
	if strings.TrimSpace(text) == "" {
		text = either(p.state == pipeSetup, "Nothing yet. Enter writes it.", "Nothing yet.")
	}
	a.put(r.x, r.y, r.x+r.w, title, a.th.accent)
	var lines []string
	for _, para := range strings.Split(text, "\n") {
		lines = append(lines, wrapText(para, r.w)...)
	}
	p.scroll = max(0, min(p.scroll, len(lines)-(r.h-1)))
	for i, line := range lines[min(p.scroll, len(lines)):] {
		if i >= r.h-1 {
			break
		}
		a.put(r.x, r.y+1+i, r.x+r.w, line, a.th.primary)
	}
}
