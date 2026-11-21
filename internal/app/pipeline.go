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

// Pipelines: one prompt goes through columns of Claude Code agents, from Plan to Report, and the user
// decides between them. The columns in between (Implement, Test, Document) can be added and removed,
// and every agent has its own model, effort and task, so three implementers can each take a part at
// their own effort, or two testers each a kind of check. Every agent is a native thread (O3), so its
// chat, approvals and changes are where they always are. The pipeline only sends the messages, waits
// for the turns to end, and draws the flow.
//
// ponytail: the agents of a column share one folder, and the plan splits their work by file. A
// worktree per agent (O5) is the upgrade if they step on each other. A pipeline isn't saved: its
// threads are, and a new pipeline starts from the same settings.

// The kinds of column.
const (
	stPlan = iota
	stImpl
	stTest
	stDocs
	stReport
)

var stageKinds = [...]struct{ name, icon string }{
	stPlan: {"Plan", "◇"}, stImpl: {"Implement", "⚒"}, stTest: {"Test", "⚗"}, stDocs: {"Document", "✎"}, stReport: {"Report", "≡"},
}

// What a pipeline is doing.
const (
	pipeSetup    = iota // Being set up.
	pipeRunning         // Column run is working.
	pipeDeciding        // Waiting for the user after column run.
	pipeDone
	pipeStopped
)

const (
	maxAgents = 5  // The most agents a column has.
	maxStages = 10 // The most columns, Plan and Report included.
)

// pipeAgent is one agent's settings, and its thread once it starts.
type pipeAgent struct {
	model, effort string // Empty is Claude Code's default.
	task          string // Its part, or its checks. Empty takes a share of the column's work.
	e             *sessionEntry
}

type pipeStage struct {
	kind   int
	rules  string // The prompt, for Plan. The constraints every agent of the column follows, for the others.
	agents []*pipeAgent
	out    string // What its agents said last.
}

type pipeline struct {
	dir     string
	mode    string // The agents' permission mode.
	stages  []*pipeStage
	state   int
	run     int // The column working, or the last one that did.
	busy    map[*sessionEntry]bool
	sel, ag int // The column and agent the keys are on.
	left    int // The first column shown, when they don't all fit.
	scroll  int // Of the text under the flow.
	failed  int // Test agents whose verdict wasn't PASS.
}

func newStage(kind int) *pipeStage { return &pipeStage{kind: kind, agents: []*pipeAgent{{}}} }

func newPipeline(dir string) *pipeline {
	p := &pipeline{dir: dir, mode: "acceptEdits", busy: map[*sessionEntry]bool{}}
	for _, k := range []int{stPlan, stImpl, stTest, stDocs, stReport} {
		p.stages = append(p.stages, newStage(k))
	}
	return p
}

// name is a column's name: its kind, numbered when there are several of it.
func (p *pipeline) name(i int) string {
	kind := p.stages[i].kind
	n, nth := 0, 0
	for j, st := range p.stages {
		if st.kind == kind {
			n++
			if j <= i {
				nth = n
			}
		}
	}
	return stageKinds[kind].name + either(n > 1, fmt.Sprintf(" %d", nth), "")
}

func (p *pipeline) agentName(i, k int) string {
	return p.name(i) + either(len(p.stages[i].agents) > 1, fmt.Sprintf(" #%d", k+1), "")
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

// renewPipeline sets up a new pipeline with the last one's columns and settings.
func (a *app) renewPipeline() {
	old := a.pipe
	a.pipe = newPipeline(a.dirPath())
	a.pipe.mode, a.pipe.stages = old.mode, nil
	for _, st := range old.stages {
		ns := &pipeStage{kind: st.kind, rules: st.rules}
		for _, ag := range st.agents {
			ns.agents = append(ns.agents, &pipeAgent{model: ag.model, effort: ag.effort, task: ag.task})
		}
		a.pipe.stages = append(a.pipe.stages, ns)
	}
}

// Setting up.

// addStage asks which kind of column to add after the selected one.
func (a *app) addStage() {
	p := a.pipe
	if len(p.stages) >= maxStages {
		a.message = fmt.Sprintf("A pipeline has at most %d columns.", maxStages)
		return
	}
	kinds := []int{stImpl, stTest, stDocs}
	var labels []string
	for _, k := range kinds {
		labels = append(labels, stageKinds[k].icon+" "+stageKinds[k].name)
	}
	a.switcher = &switcher{title: "Add a column after " + p.name(p.sel), labels: labels, pick: func(i int) {
		at := min(p.sel+1, len(p.stages)-1) // Report stays last.
		st := newStage(kinds[i])
		if cur := p.stages[p.sel].agents[p.ag]; p.stages[p.sel].kind != stPlan {
			st.agents[0].model, st.agents[0].effort = cur.model, cur.effort
		}
		p.stages = slices.Insert(p.stages, at, st)
		p.sel, p.ag = at, 0
	}}
}

func (a *app) removeStage() {
	p := a.pipe
	st := p.stages[p.sel]
	if st.kind == stPlan || st.kind == stReport {
		a.message = p.name(p.sel) + " can't be removed."
		return
	}
	if st.kind == stImpl && len(p.of(stImpl)) == 1 {
		a.message = "A pipeline needs an Implement column."
		return
	}
	name := p.name(p.sel)
	a.ask("Remove the "+name+" column?", choice{'y', "Remove", func() {
		p.stages = slices.Delete(p.stages, p.sel, p.sel+1)
		p.sel, p.ag = min(p.sel, len(p.stages)-1), 0
	}}, choice{'n', "Cancel", func() {}})
}

// of is the columns of a kind.
func (p *pipeline) of(kind int) []int {
	var out []int
	for i, st := range p.stages {
		if st.kind == kind {
			out = append(out, i)
		}
	}
	return out
}

// editRules edits Plan's prompt, or another column's constraints.
func (a *app) editRules(i int) {
	st := a.pipe.stages[i]
	label := either(st.kind == stPlan, "The prompt, for Plan:", a.pipe.name(i)+"'s constraints, for all its agents (optional):")
	a.ask1Line(label, st.rules, func(text string) { st.rules = text })
}

// knownModels is what the model picker offers: what a running Claude Code said it has, or its aliases.
func (a *app) knownModels() []string {
	for _, e := range a.sessions.entries {
		if e.chat != nil && len(e.chat.models) > 0 {
			return e.chat.models
		}
	}
	return []string{"opus", "sonnet", "haiku"}
}

func (a *app) chooseAgentModel(ag *pipeAgent) {
	models := a.knownModels()
	labels := append([]string{"Claude Code's default"}, models...)
	a.switcher = &switcher{title: "Model", labels: labels, pick: func(i int) {
		ag.model = either(i == 0, "", labels[i])
	}}
}

func (a *app) chooseAgentEffort(ag *pipeAgent) {
	labels := slices.Clone(efforts)
	labels[0] = "Claude Code's default"
	a.switcher = &switcher{title: "Effort", labels: labels, pick: func(i int) { ag.effort = efforts[i] }}
}

// Running.

func (a *app) startPipeline() {
	p := a.pipe
	if strings.TrimSpace(p.stages[0].rules) == "" {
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
	a.pipeStage(0, "")
}

// pipeSend sends each agent of a column its message, starting the agents the first time.
func (a *app) pipeSend(i int, msg func(k int, ag *pipeAgent, first bool) string) {
	p := a.pipe
	p.state, p.run, p.sel, p.ag, p.scroll = pipeRunning, i, i, 0, 0
	for k, ag := range p.stages[i].agents {
		first := ag.e == nil
		if first {
			if ag.e = a.pipeThread(p.agentName(i, k), ag); ag.e == nil {
				a.pipeStop()
				return
			}
		}
		if ag.e.chat == nil && !a.pipeWake(ag.e) {
			a.pipeStop()
			return
		}
		p.busy[ag.e] = true
		a.sendChat(ag.e.chat, msg(k, ag, first))
	}
}

// pipeThread starts a thread for an agent, leaving the pipeline shown.
func (a *app) pipeThread(name string, ag *pipeAgent) *sessionEntry {
	id, err := session.NewID()
	if err != nil {
		a.message = err.Error()
		return nil
	}
	e := &sessionEntry{}
	e.ID, e.Name, e.Harness, e.Dir, e.Created, e.Mode = id, "Pipeline "+name, "Claude Code", a.pipe.dir, time.Now(), a.pipe.mode
	e.Model, e.Effort = ag.model, ag.effort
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

// pipeNext goes on once every agent of the working column has answered.
func (a *app) pipeNext() {
	p := a.pipe
	i := p.run
	st := p.stages[i]
	st.out = replies(st)
	switch st.kind {
	case stReport:
		p.state, p.sel, p.ag = pipeDone, i, 0
		a.pipeTell("The pipeline's report is ready.")
		return
	case stPlan:
		a.pipeDecide()
		return
	case stTest:
		p.failed = 0
		for _, ag := range st.agents {
			if !passed(lastReply(ag.e.chat)) {
				p.failed++
			}
		}
		if p.failed > 0 {
			a.pipeDecide()
			return
		}
	}
	if p.stages[i+1].kind == stReport {
		a.pipeDecide()
		return
	}
	a.pipeStage(i+1, "")
}

// implFor is the Implement column that fixes what column i found: the last one before it, or the first.
func (p *pipeline) implFor(i int) int {
	impls := p.of(stImpl)
	for _, j := range slices.Backward(impls) {
		if j < i {
			return j
		}
	}
	return impls[0]
}

// pipeDecide asks the user what's next, after the plan, failed tests, or the finished work. Esc
// leaves it for later, and d in the pipeline asks again.
func (a *app) pipeDecide() {
	p := a.pipe
	st := p.stages[p.run]
	p.state = pipeDeciding
	first := p.of(stImpl)[0]
	later := choice{'l', "Later", func() { a.message = "d in the pipeline decides." }}
	stop := choice{'s', "Stop", a.pipeStop}
	note := func(label string, then func(string)) choice {
		return choice{'n', label, func() { a.ask1Line("Note for the agents:", "", then) }}
	}
	switch {
	case st.kind == stPlan:
		a.pipeTell("The plan is ready for you.")
		a.ask("The plan is ready: Enter on Plan reads it. Go on?",
			choice{'a', "Approve", func() { a.pipeStage(1, "") }},
			choice{'r', "Re-roll", func() { a.pipeStage(0, "") }},
			note("Re-roll with a note…", func(n string) { a.pipeStage(0, n) }), stop, later)
	case st.kind == stTest && p.failed > 0:
		a.pipeTell("The tests failed.")
		back := p.implFor(p.run)
		a.ask(fmt.Sprintf("%d of %d agents of %s found problems. Send their reports back to %s?", p.failed, len(st.agents), p.name(p.run), p.name(back)),
			choice{'c', "Correct", func() { a.pipeStage(back, "The tests failed. Fix what they found:\n\n"+st.out) }},
			stop, later)
	default:
		a.pipeTell("The work is ready for your review.")
		a.ask("The work went through every column. Approve it for the report?",
			choice{'a', "Approve", func() { a.pipeStage(len(p.stages)-1, "") }},
			choice{'r', "Re-roll", func() { a.pipeStage(first, "Improve the implementation where you can.") }},
			note("Re-roll with a note…", func(n string) { a.pipeStage(first, n) }), stop, later)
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

// closePipeline puts the pipeline away. A running one is asked about first, and its threads stay in
// the sidebar either way.
func (a *app) closePipeline() {
	p := a.pipe
	if p == nil {
		return
	}
	done := func() {
		if p.state == pipeRunning || p.state == pipeDeciding {
			a.pipeStop()
		}
		a.pipe = nil
		a.tabFocused = false
	}
	if p.state != pipeRunning && p.state != pipeDeciding {
		done()
		return
	}
	a.ask("The pipeline is running, and closing stops it. Its threads stay in the sidebar.", choice{'c', "Close", done}, choice{'k', "Keep running", func() {}})
}

// The columns' messages. Each agent gets the whole brief the first time, and what changed after.

// pipeStage runs column i.
func (a *app) pipeStage(i int, note string) {
	p := a.pipe
	st := p.stages[i]
	task := "The task: " + p.stages[0].rules
	plan := "\n\nThe plan:\n\n" + p.stages[0].out
	n := len(st.agents)
	focus := func(ag *pipeAgent) string { return either(ag.task == "", "", ": "+ag.task) }
	switch st.kind {
	case stPlan:
		parts, focused := p.parts()
		a.pipeSend(i, func(_ int, _ *pipeAgent, first bool) string {
			if !first {
				return "Plan it again, differently, with the same headings." + noted(note)
			}
			return "You are the planning agent of a pipeline. Don't change any files: read what you need, then write a plan.\n\n" + task + "\n\n" +
				fmt.Sprintf("%d implementation agent(s) will work on it at the same time, in this folder. Split the work into %d part(s) that touch different files where you can, each under a heading \"## Part k\".", parts, parts) +
				either(focused == "", "", "\n\nThe user gave some parts a focus:\n"+focused) +
				rules("The implementation must follow these rules", p.implRules()) + noted(note)
		})
	case stImpl:
		a.pipeSend(i, func(k int, ag *pipeAgent, first bool) string {
			if !first {
				return "Another round on your part:\n\n" + note + "\n\nWhen you're done, sum up what you changed in a few lines."
			}
			part, parts := p.part(i, k)
			return fmt.Sprintf("You are implementation agent %d of %d in a pipeline. The others work in this folder at the same time, so change only what your part needs.\n\n", part, parts) +
				task + plan + p.before(i) + "\n\n" +
				fmt.Sprintf("Your part is \"Part %d\"%s. If the plan has no parts, take the %d%s share of it.", part, focus(ag), part, ordinal(part)) +
				rules("Rules", st.rules) + noted(note) +
				"\n\nWhen you're done, sum up what you changed in a few lines."
		})
	case stTest:
		end := "\n\nEnd your reply with what failed, if anything, and then a last line that is exactly VERDICT: PASS or VERDICT: FAIL."
		a.pipeSend(i, func(k int, ag *pipeAgent, first bool) string {
			if !first {
				return "The implementation changed. Test it again. What changed:\n\n" + p.stages[p.implFor(i)].out + end
			}
			checks := rules(fmt.Sprintf("Checks to make. If there are several, share them with the other test agents: take the %d%s, then every %d%s after it", k+1, ordinal(k+1), n, ordinal(n)), st.rules)
			if ag.task != "" {
				checks = "\n\nYour checks: " + ag.task + rules("Every test agent also follows", st.rules)
			}
			return fmt.Sprintf("You are test agent %d of %d in a pipeline. Don't change the project's code: test it. You may add test files.\n\n", k+1, n) +
				task + p.before(i) + checks + end
		})
	case stDocs:
		a.pipeSend(i, func(k int, ag *pipeAgent, first bool) string {
			if !first {
				return "The implementation changed. Bring your documentation up to date. What changed:\n\n" + p.stages[p.implFor(i)].out
			}
			return fmt.Sprintf("You are documentation agent %d of %d in a pipeline. Document what was built; change no code.", k+1, n) +
				either(ag.task == "", "", " Your part: "+ag.task) + "\n\n" +
				task + plan + p.before(i) + rules("Rules", st.rules) + "\n\nWhen you're done, list the files you wrote."
		})
	case stReport:
		a.pipeSend(i, func(int, *pipeAgent, bool) string {
			return "You are the reporting agent of a pipeline. Change no files. Write the final report for the user: what was asked, the plan, what changed and where, the test results, the documentation, and anything left open.\n\n" +
				task + plan + p.before(i) + rules("Rules", st.rules)
		})
	}
}

// parts counts the implementation agents, and lists the ones the user gave a task.
func (p *pipeline) parts() (int, string) {
	n, focused := 0, ""
	for _, i := range p.of(stImpl) {
		for _, ag := range p.stages[i].agents {
			n++
			if ag.task != "" {
				focused += fmt.Sprintf("- Part %d: %s\n", n, ag.task)
			}
		}
	}
	return n, focused
}

// part is agent k of column i's part number, counting through every Implement column, and how many there are.
func (p *pipeline) part(i, k int) (int, int) {
	n, mine := 0, 0
	for _, j := range p.of(stImpl) {
		if j == i {
			mine = n + k + 1
		}
		n += len(p.stages[j].agents)
	}
	return mine, n
}

func (p *pipeline) implRules() string {
	var out []string
	for _, i := range p.of(stImpl) {
		if r := strings.TrimSpace(p.stages[i].rules); r != "" {
			out = append(out, r)
		}
	}
	return strings.Join(out, "; ")
}

// before is what the columns between Plan and column i said.
func (p *pipeline) before(i int) string {
	var b strings.Builder
	for j := 1; j < i; j++ {
		if out := p.stages[j].out; out != "" {
			fmt.Fprintf(&b, "\n\nWhat %s did:\n\n%s", p.name(j), out)
		}
	}
	return b.String()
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

// replies is what a column's agents said, one after the other.
func replies(st *pipeStage) string {
	if len(st.agents) == 1 {
		return lastReply(st.agents[0].e.chat)
	}
	var out []string
	for _, ag := range st.agents {
		out = append(out, "### "+ag.e.Name+"\n\n"+lastReply(ag.e.chat))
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
	if i, k := p.asking(); i >= 0 && p.state == pipeRunning && (name == "y" || name == "a" || name == "n") {
		p.sel, p.ag = i, k
		e := p.stages[i].agents[k].e
		if it := e.chat.pendingApproval(); it.questions != nil {
			a.message = "It asks a question: Enter opens its thread to answer it."
		} else {
			a.answerTool(e, it, name != "n", name == "a")
		}
		return
	}
	st := p.stages[p.sel]
	ag := st.agents[p.ag]
	setup := p.state == pipeSetup
	if !setup && strings.Contains("+=-cmeaA", name) && len(name) == 1 || !setup && (name == "delete" || name == "backspace") {
		a.message = "The columns and agents are set before the pipeline runs."
		return
	}
	switch name {
	case "esc":
		a.tabFocused = false
	case "left", "right":
		p.sel = max(0, min(len(p.stages)-1, p.sel+pick(name == "left", -1, 1)))
		p.ag, p.scroll = 0, 0
	case "up", "down":
		p.ag = max(0, min(len(st.agents)-1, p.ag+pick(name == "up", -1, 1)))
		p.scroll = 0
	case "pgup", "pgdn":
		p.scroll = max(0, p.scroll+pick(name == "pgup", -10, 10))
	case "enter":
		switch {
		case setup && st.kind == stPlan:
			a.editRules(p.sel)
		case setup:
			a.ask1Line(p.agentName(p.sel, p.ag)+"'s task (optional):", ag.task, func(text string) { ag.task = text })
		case ag.e != nil:
			a.openEntry(ag.e)
		default:
			a.message = "That agent hasn't started yet."
		}
	case "c":
		a.editRules(p.sel)
	case "m":
		a.chooseAgentModel(ag)
	case "e":
		a.chooseAgentEffort(ag)
	case "+", "=", "-":
		if st.kind == stPlan || st.kind == stReport {
			a.message = p.name(p.sel) + " has one agent."
			return
		}
		if name == "-" {
			if len(st.agents) > 1 {
				st.agents = slices.Delete(st.agents, p.ag, p.ag+1)
				p.ag = min(p.ag, len(st.agents)-1)
			}
			return
		}
		if len(st.agents) < maxAgents {
			st.agents = slices.Insert(st.agents, p.ag+1, &pipeAgent{model: ag.model, effort: ag.effort})
			p.ag++
		}
	case "a", "A":
		a.addStage()
	case "delete", "backspace":
		a.removeStage()
	case "p":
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
			"Enter " + either(p.stages[p.sel].kind == stPlan, "prompt", "task") + "  m model  e effort  c constraints  +/- agent  a/Del column  p mode (" + p.mode + ")  r run"
	case pipeRunning:
		if i, k := p.asking(); i >= 0 {
			return "Working: " + p.name(p.run), "y allow  a always  n deny (" + p.agentName(i, k) + ")  Enter opens its thread  x stop"
		}
		return "Working: " + p.name(p.run), "←→↑↓ agent  Enter opens its thread  x stop"
	case pipeDeciding:
		return "Waiting for you", "d decide  Enter opens an agent's thread  x stop"
	case pipeDone:
		return "Done", "Enter on Report opens it  n new pipeline"
	}
	return "Stopped", "Enter opens an agent's thread  n new pipeline"
}

// asking is the agent waiting for the user to answer an approval or a question: the selected one if
// it is, else the first. -1, -1 when none is.
func (p *pipeline) asking() (int, int) {
	waits := func(ag *pipeAgent) bool { return ag.e != nil && ag.e.chat != nil && ag.e.chat.pendingApproval() != nil }
	if waits(p.stages[p.sel].agents[p.ag]) {
		return p.sel, p.ag
	}
	for i, st := range p.stages {
		for k, ag := range st.agents {
			if waits(ag) {
				return i, k
			}
		}
	}
	return -1, -1
}

// pipeStatus is the pipeline in a line, for its header and the sidebar: an agent waiting on the user
// first, then what it's doing.
func (a *app) pipeStatus() (string, tcell.Style) {
	p := a.pipe
	if i, k := p.asking(); i >= 0 {
		return "● Needs you: " + p.agentName(i, k), a.th.success.Bold(true)
	}
	status, _ := p.hint()
	switch p.state {
	case pipeDeciding:
		return status, a.th.success.Bold(true)
	case pipeRunning:
		return status, a.th.accent
	}
	return status, a.th.muted
}

// settings is how an agent's model and effort read.
func (ag *pipeAgent) settings() string {
	return either(ag.model == "", "default", ag.model) + either(ag.effort == "", "", " · "+ag.effort)
}

// drawPipe draws the pipeline in the main area: the title, the columns of agents joined by wires,
// each column's constraints under it, and the selected agent's text.
func (a *app) drawPipe(r rect) {
	p := a.pipe
	maxX := r.x + r.w
	setup := p.state == pipeSetup
	_, keys := p.hint()
	x := a.put(r.x+1, r.y, maxX, "⛓ Pipeline", a.th.primary.Bold(true))
	buttons := []headerButton{{" ✚ New thread ", " ✚ ", a.th.accent, a.openSessionPicker}}
	if setup && len(p.stages) < maxStages {
		buttons = append(buttons, headerButton{" + Column ", " + ", a.th.accent, func() {
			a.tabFocused = true
			a.addStage()
		}})
	}
	buttons = append(buttons, headerButton{" × Close ", " × ", a.th.muted, a.closePipeline})
	bx := a.headerButtons(r.y, x+2, maxX-1, buttons) // The buttons come first, and the status gets what's left.
	status, style := a.pipeStatus()
	a.put(x+2, r.y, bx-1, status, style)
	a.fillBorder(rect{r.x, r.y + 1, r.w, 1}, a.th.border)

	// The columns that fit, scrolled to keep the selected one in sight.
	n := len(p.stages)
	gap := pick(r.w >= 100, 5, 3)
	colW := max(16, min(26, (r.w-2-(n-1)*gap)/n))
	vis := max(1, min(n, (r.w-2+gap)/(colW+gap)))
	p.left = max(0, min(p.left, p.sel, n-vis))
	if p.sel >= p.left+vis {
		p.left = p.sel - vis + 1
	}
	if p.left > 0 {
		a.put(r.x, r.y+2, maxX, "◀", a.th.accent)
	}
	if p.left+vis < n {
		a.put(maxX-1, r.y+2, maxX, "▶", a.th.accent)
	}

	const boxH, rowH, cardH = 4, 5, 5
	most := 1
	for _, st := range p.stages[p.left : p.left+vis] {
		most = max(most, len(st.agents))
	}
	top := r.y + 3
	cardY := top + most*rowH
	var prev []int
	for i := p.left; i < p.left+vis; i++ {
		st := p.stages[i]
		cx := r.x + 1 + (i-p.left)*(colW+gap)
		head := stageKinds[st.kind].icon + " " + p.name(i) + either(len(st.agents) > 1, fmt.Sprintf(" ×%d", len(st.agents)), "")
		a.put(cx, r.y+2, cx+colW, runewidth.Truncate(head, colW, "…"), pick(i == p.sel, a.th.accent.Bold(true), a.th.primary))
		stage := i
		a.hits = append(a.hits, hit{area: rect{cx, r.y + 2, colW, 1}, click: func(int, int, tcell.ModMask) {
			a.tabFocused = true
			p.sel, p.ag, p.scroll = stage, 0, 0
		}})

		border := pick(i == p.sel, a.th.borderFocus, a.th.border)
		y := top + (most-len(st.agents))*rowH/2
		var mids []int
		for k, ag := range st.agents {
			icon, word, style := a.agentState(i, k)
			line := icon + " " + word
			if setup {
				line, style = either(ag.task == "", "its share", ag.task), pick(ag.task == "", a.th.muted, a.th.primary)
				switch st.kind {
				case stPlan:
					line = "plans the parts"
				case stReport:
					line = "writes the report"
				}
			}
			if i == p.sel && k == p.ag {
				style = style.Bold(true).Reverse(true)
			}
			title := p.agentName(i, k)
			if runewidth.StringWidth(title) > colW-6 && len(st.agents) > 1 { // The column's heading names it.
				title = fmt.Sprintf("#%d", k+1)
			}
			a.pipeBox(cx, y, colW, title, []string{line, ag.settings()}, border, style, a.th.muted)
			agent := k
			a.hits = append(a.hits, hit{area: rect{cx, y, colW, boxH}, click: func(int, int, tcell.ModMask) {
				a.tabFocused = true
				p.sel, p.ag, p.scroll = stage, agent, 0
			}})
			mids = append(mids, y+1)
			y += rowH
		}
		if i > p.left {
			reached := p.state != pipeSetup && p.run >= i
			a.pipeWires(cx-gap, gap, prev, mids, pick(reached, a.th.accent, a.th.border))
		}
		prev = mids

		// The column's constraints, or Plan's prompt, as a card under it.
		text := strings.TrimSpace(st.rules)
		if text == "" {
			text = either(st.kind == stPlan, "No prompt yet: Enter writes it.", "None.")
		}
		var lines []string
		for _, para := range strings.Split(text, "\n") {
			lines = append(lines, wrapText(para, colW-4)...)
		}
		if len(lines) > cardH-2 {
			lines = append(lines[:cardH-3], runewidth.Truncate(lines[cardH-3], colW-5, "")+"…")
		}
		for len(lines) < cardH-2 {
			lines = append(lines, "")
		}
		a.pipeBox(cx, cardY, colW, either(st.kind == stPlan, "Prompt", either(colW >= 17, "Constraints", "Rules")), lines, a.th.border, a.th.primary, a.th.primary)
		a.hits = append(a.hits, hit{area: rect{cx, cardY, colW, cardH}, click: func(int, int, tcell.ModMask) {
			a.tabFocused = true
			p.sel, p.ag, p.scroll = stage, 0, 0
			if p.state == pipeSetup {
				a.editRules(stage)
			}
		}})
	}

	y := cardY + cardH
	keyStyle := a.th.muted
	if _, k := p.asking(); k >= 0 && p.state == pipeRunning {
		keyStyle = a.th.success.Bold(true)
	}
	if p.state == pipeDeciding && len(a.prompts) > 0 { // The question waiting, which the status line also asks.
		keys, keyStyle = "▶ "+a.prompts[0].text, a.th.success.Bold(true)
		for _, c := range a.prompts[0].choices {
			keys += fmt.Sprintf("  [%c] %s", c.key, c.label)
		}
	}
	a.put(r.x+1, y, maxX, keys, keyStyle)
	a.fillBorder(rect{r.x, y + 1, r.w, 1}, a.th.border)
	a.pipeText(rect{r.x + 1, y + 2, r.w - 2, r.y + r.h - y - 2})
}

// agentState is how an agent box reads once the pipeline runs: its mark, a word, and their colour.
func (a *app) agentState(stage, k int) (string, string, tcell.Style) {
	p := a.pipe
	e := p.stages[stage].agents[k].e
	switch {
	case e == nil:
		return "○", "waiting", a.th.muted
	case e.chat == nil:
		return "✗", "stopped", a.th.err
	case e.chat.pendingApproval() != nil:
		return "●", "needs you", a.th.success
	case p.busy[e] || e.chat.busy:
		return "◐", "working", a.th.accent
	case p.stages[stage].kind == stTest && passed(lastReply(e.chat)):
		return "✓", "pass", a.th.success
	case p.stages[stage].kind == stTest:
		return "✗", "fail", a.th.err
	}
	return "✓", "done", a.th.success
}

// pipeBox draws a rounded box with a title on its top line and a line of text per row: the first in
// first's style, the rest in rest's.
func (a *app) pipeBox(x, y, w int, title string, lines []string, border, first, rest tcell.Style) {
	edge := strings.Repeat("─", w-2)
	a.put(x, y, x+w, "╭"+edge+"╮", border)
	if title != "" {
		a.put(x+2, y, x+w-1, runewidth.Truncate(" "+title+" ", w-4, "…"), border)
	}
	for i, line := range lines {
		a.put(x, y+1+i, x+w, "│"+strings.Repeat(" ", w-2)+"│", border)
		a.put(x+2, y+1+i, x+w-1, runewidth.Truncate(line, w-3, "…"), pick(i == 0, first, rest))
	}
	a.put(x, y+1+len(lines), x+w, "╰"+edge+"╯", border)
}

// pipeWires joins one column's boxes to the next's through a bus in the gap: from every box on the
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

// pipeText shows the selected agent's last answer, or while setting up, its settings and its column's.
func (a *app) pipeText(r rect) {
	p := a.pipe
	if r.h <= 0 || r.w <= 0 {
		return
	}
	st := p.stages[p.sel]
	ag := st.agents[p.ag]
	var title, text string
	switch {
	case p.state == pipeSetup && st.kind == stPlan:
		title = "Plan: the prompt"
		text = either(st.rules == "", "Nothing yet. Enter writes it.", st.rules) + "\n\nModel: " + ag.settings()
	case p.state == pipeSetup:
		title = p.agentName(p.sel, p.ag)
		text = "Model and effort: " + ag.settings() + "\n" +
			"Task: " + either(ag.task == "", "a share of the column's work (Enter gives it one)", ag.task) + "\n" +
			"Column constraints: " + either(st.rules == "", "none (c adds them)", st.rules)
	case ag.e != nil && ag.e.chat != nil && ag.e.chat.pendingApproval() != nil:
		it := ag.e.chat.pendingApproval()
		title = ag.e.Name + " needs you"
		text = "◆ " + it.tool + " asks to run: " + it.input + "\n\n[y] Allow once   [a] Always   [n] Deny   Enter opens its thread"
		if it.questions != nil {
			text = "◆ It asks you a question. Enter opens its thread to answer it."
		}
	case ag.e != nil:
		title, text = ag.e.Name+": last answer", lastReply(ag.e.chat)
		if ag.e.chat != nil && ag.e.chat.busy {
			text = either(ag.e.chat.live == "", "Working…", ag.e.chat.live)
		}
	default:
		title = p.agentName(p.sel, p.ag)
	}
	if strings.TrimSpace(text) == "" {
		text = "Nothing yet."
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
