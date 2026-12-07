package app

import (
	"fmt"
	"maps"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Juan17la/lazycode/internal/agent"
	"github.com/Juan17la/lazycode/internal/session"
)

// Pipelines: one prompt goes through steps of Claude Code agents, from Plan to Report, and the user
// decides between them. The steps in between (Implement, Test, Optimize, Document) can be added and removed,
// and every agent has its own model, effort and task, so three implementers can each take a part at
// their own effort, or two testers each a kind of check. Every agent is a native thread (O3), so its
// chat, approvals and changes are where they always are. The pipeline only sends the messages, waits
// for the turns to end, and draws the flow.
//
// ponytail: the agents of a step share one folder, and the plan splits their work by file. A
// worktree per agent (O5) is the upgrade if they step on each other. A pipeline isn't saved: its
// threads are, and a new pipeline starts from the same settings.

// The kinds of step.
const (
	stPlan = iota
	stImpl
	stTest
	stDocs
	stReport
	stOptimize
)

// stageKinds names each kind of step, and says what its agents do, for the step picker and the
// settings under the flow.
var stageKinds = [...]struct{ name, icon, short, does, task string }{
	stPlan:     {"Plan", "◇", "gives every agent its task", "Reads the project and the pipeline's shape, and writes each agent's task, for you to approve.", ""},
	stImpl:     {"Implement", "⚒", "write the code", "Its agents write the code, each one its own part, at the same time.", "This agent's part of the work, like \"the login form\". Left empty, it takes an equal share of what Plan splits up."},
	stTest:     {"Test", "⚗", "check the work: pass or fail", "Its agents check the work and say pass or fail. A fail can send it back to Implement.", "The checks this agent makes, like \"load test at 100 users a second\". Left empty, it takes a share of the step's checks."},
	stOptimize: {"Optimize", "↯", "faster and simpler, same behaviour", "Its agents make what was built faster, smaller and simpler, without changing what it does.", "What this agent makes faster or simpler, like \"the database queries\". Left empty, it takes a share of the step."},
	stDocs:     {"Document", "✎", "write the documentation", "Its agents document what was built, and change no code.", "What this agent documents, like \"the README\". Left empty, it takes a share of the step."},
	stReport:   {"Report", "≡", "sums it all up", "Writes the final report: what was asked, what changed, the tests and what's left.", ""},
}

// addable is the kinds of step that can be added, in the order the picker shows them. Report only
// when it was taken away, and always at the end.
var addable = []int{stImpl, stTest, stOptimize, stDocs, stReport}

// What a pipeline is doing.
const (
	pipeSetup    = iota // Being set up.
	pipeRunning         // Step run is working.
	pipeDeciding        // Waiting for the user after step run.
	pipeDone
	pipeStopped
	pipePaused // Waiting to be resumed, where resume says: saved, so it lasts after LazyCode closes.
)

const (
	maxAgents  = 50 // The most agents a step has: past what fits, a step's column scrolls.
	menuAgents = 5  // The counts the Agents menu lists, before Other.
	maxStages  = 10 // The most steps, Plan and Report included.
)

// pipeAgent is one agent's settings, and its thread once it starts.
type pipeAgent struct {
	provider      string   // The tool it is: Claude Code, OpenCode or Codex. Empty is Claude Code.
	model, effort string   // Empty is the tool's default.
	task          string   // Its part, or its checks. Empty takes a share of the step's work.
	rules         string   // Constraints for it alone, followed with the step's.
	skills        []string // Claude Code skills and plugins it's told to use.
	plugins       []string
	last          string // Its last answer, kept for when its thread isn't running, as after a restart.
	e             *sessionEntry
}

// reply is the agent's last answer: its chat's, or the one kept.
func (ag *pipeAgent) reply() string {
	if ag.e != nil && ag.e.chat != nil {
		if r := lastReply(ag.e.chat); r != "" {
			return r
		}
	}
	return ag.last
}

// tool is the agent's tool.
func (ag *pipeAgent) tool() string { return either(ag.provider == "", "Claude Code", ag.provider) }

// uses is what an agent's first message says about its skills and plugins. Claude Code's skills are
// named as its commands are.
func (ag *pipeAgent) uses() string {
	var out string
	if len(ag.skills) > 0 {
		prefix := either(ag.tool() == "Claude Code", "/", "")
		out += "\n\nUse these skills where they help: " + prefix + strings.Join(ag.skills, ", "+prefix) + "."
	}
	if len(ag.plugins) > 0 {
		out += "\n\nUse these " + ag.tool() + " plugins where they help: " + strings.Join(ag.plugins, ", ") + "."
	}
	return out
}

// copyAgent is a new agent with ag's settings, but not its task or thread.
func copyAgent(ag *pipeAgent) *pipeAgent {
	return &pipeAgent{provider: ag.provider, model: ag.model, effort: ag.effort, skills: slices.Clone(ag.skills), plugins: slices.Clone(ag.plugins)}
}

type pipeStage struct {
	kind   int
	rules  string // The prompt, for Plan. The rules every agent of the step follows, for the others.
	agents []*pipeAgent
	top    int    // The first agent shown, when they don't all fit.
	out    string // What its agents said last.
	review bool   // The user reviews what it did before the next step starts. Plan's always is.
}

type pipeline struct {
	id      string // The run, which its agents' threads carry as Pipeline.
	dir     string
	perm    string            // What its agents may do unasked: ask, critical, all or custom.
	limit   int               // Pause once the plan's usage reaches this percent; 0 never.
	full    bool              // Agents get Claude Code's whole context, not the lean one.
	custom  map[string]string // Personalize's table, kind by kind.
	stages  []*pipeStage
	state   int
	run     int // The step working, or the last one that did.
	busy    map[*sessionEntry]bool
	sel, ag int // The step and agent the keys are on.
	left    int // The first step shown, when they don't all fit.
	fit     int // The agents a column shows when it has more than fit, as last drawn.
	scroll  int // Of the agent's chat, under the flow.
	failed  int // Test agents whose verdict wasn't PASS.
	// The panels under the flow, and which has the keys.
	focus            int
	setRow, skillRow int                    // The row picked in Settings, and in Skills.
	field            *textField             // The text being written: the prompt, a step's constraints or an agent's task.
	own              bool                   // The Constraints panel writes the selected agent's own, not the whole step's.
	say              *textField             // Typed to the selected agent while it runs: a message, or an answer.
	models           map[string][]string    // Each tool's models, once known.
	extras           map[string][2][]string // Each tool's skills and plugins installed, once read.
	spots            map[string]rect        // Where the panels' menus open from, as last drawn.
	// Pausing: at the end of the step working, or at once, and where to go on from.
	pausing    bool
	resume     *pipeResume
	halted     map[*sessionEntry]bool // Agents stopped part way by Pause now, which go on when it resumes.
	continuing bool                   // Resuming them: they're told to go on, not given their brief again.
	asked      *prompt                // A question waiting on the status line, if any.
	review     *pipeReview            // The decision waiting, shown over the flow, unless put off for later.
}

// pipeResume is where a paused pipeline goes on: running step Step (with Note), asking the decision
// after step Step, or telling the agents halted in step Step to go on.
type pipeResume struct {
	Step   int    `json:"step"`
	Note   string `json:"note,omitempty"`
	Decide bool   `json:"decide,omitempty"`
	Cont   bool   `json:"continue,omitempty"`
}

// What has the pipeline's keys.
const (
	pfFlow     = iota // The steps and agents.
	pfSettings        // Provider, model, effort, agents and mode.
	pfSkills          // The skills and plugins to use.
	pfText            // The prompt, or a step's constraints.
	pfTask            // The selected agent's task.
	pfChat            // Talking to the selected agent while it runs.
)

func newStage(kind int) *pipeStage {
	return &pipeStage{kind: kind, agents: []*pipeAgent{{model: lightModel(kind)}}, review: kind == stPlan || kind == stImpl}
}

// lightModel is a new agent's model: Haiku for writing up documentation and the report, which don't need
// a large model, so a run spends the plan's limit on the code. "" is the tool's default.
func lightModel(kind int) string {
	if kind == stDocs || kind == stReport {
		return "claude-haiku-5-5"
	}
	return ""
}

// defaultLimit is the plan usage, in percent, a new pipeline pauses at.
const defaultLimit = 80

// limitChoices are Usage limit's choices: pause at that percent of the plan's limit, or 0 for never.
var limitChoices = []int{50, 70, 80, 90, 0}

func limitLabel(n int) string {
	if n == 0 {
		return "never pause"
	}
	return fmt.Sprintf("pause at %d%%", n)
}

// leanTools are the built-in tools each kind of step's agents get in a lean context: no sub-agents,
// which start over with a whole context each, and nothing else Claude Code has but they don't use.
var leanTools = map[int]string{
	stPlan:     "Read,Bash,WebSearch",
	stImpl:     "Read,Bash,Edit,Write,NotebookEdit,WebSearch",
	stTest:     "Read,Bash,Edit,Write",
	stOptimize: "Read,Bash,Edit,Write",
	stDocs:     "Read,Bash,Edit,Write",
	stReport:   "Read,Bash",
}

// leanArgs keep a Claude Code agent's context small: every request carries Claude Code's tools and
// MCP servers, about 21,000 tokens by default, and about 8,600 like this. The Skill tool comes only
// for an agent given skills, as it lists every skill; and MCP servers stay for one given plugins,
// which may need theirs.
func (p *pipeline) leanArgs(kind int, ag *pipeAgent) []string {
	if p.full || ag.tool() != "Claude Code" {
		return nil
	}
	tools := leanTools[kind]
	if len(ag.skills) > 0 || len(ag.plugins) > 0 {
		tools += ",Skill"
	}
	args := []string{"--tools", tools}
	if len(ag.plugins) == 0 {
		args = append(args, "--strict-mcp-config", "--mcp-config", `{"mcpServers":{}}`)
	}
	return args
}

// pipeWatchLimit pauses the pipeline once one of its agents says the plan's usage has reached the
// limit set for it, so a run can't use up the plan. Resume goes on from there.
func (a *app) pipeWatchLimit(e *sessionEntry, lim *agent.RateLimit) {
	p := a.pipe
	if p == nil || lim == nil || e.Pipeline != p.id || p.state != pipeRunning || p.limit == 0 {
		return
	}
	if lim.Status != "rejected" && lim.Used < float64(p.limit) {
		return
	}
	a.pausePipeline(true)
	when := ""
	if lim.Resets > 0 {
		when = ", which resets " + time.Unix(lim.Resets, 0).Format("Mon 15:04")
	}
	used := either(lim.Used >= 0, fmt.Sprintf("%.0f%%", lim.Used), "full")
	a.message = fmt.Sprintf("Paused: Claude's %s limit is at %s%s. Resume (p) goes on from here.", strings.ReplaceAll(lim.Kind, "_", "-"), used, when)
	a.pipeTell("The pipeline paused: Claude's usage limit is at " + used + ".")
}

// hasReport reports whether the pipeline ends with a Report step.
func (p *pipeline) hasReport() bool { return p.stages[len(p.stages)-1].kind == stReport }

// lastWork reports whether step i is the last that works on the project: nothing after it but Report.
func (p *pipeline) lastWork(i int) bool {
	return i == len(p.stages)-1 || i == len(p.stages)-2 && p.hasReport()
}

func newPipeline(dir string) *pipeline {
	id, _ := session.NewID() // A failed read leaves it empty, and the agents then show with the threads' own ID.
	p := &pipeline{id: id, dir: dir, perm: permAsk, custom: permPreset(permAsk), limit: defaultLimit, busy: map[*sessionEntry]bool{}, halted: map[*sessionEntry]bool{},
		say: newField(""), models: map[string][]string{}, extras: map[string][2][]string{}, spots: map[string]rect{}}
	for _, k := range []int{stPlan, stImpl, stTest, stDocs, stReport} {
		p.stages = append(p.stages, newStage(k))
	}
	return p
}

// name is a step's name: its kind, numbered when there are several of it.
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
		a.pipe = a.loadPipeline(a.dirPath())
	}
	if a.pipe == nil {
		a.pipe = a.freshPipeline()
	}
	a.sessions.cur, a.sessions.past = nil, nil
	a.setTab(tabPipelines)
	a.tabFocused = true
}

// renewPipeline sets up a new pipeline with the last one's steps and settings.
func (a *app) renewPipeline() {
	old := a.pipe
	a.pipe = a.freshPipeline()
	a.pipe.perm, a.pipe.custom, a.pipe.stages = old.perm, maps.Clone(old.custom), nil
	a.pipe.limit, a.pipe.full = old.limit, old.full
	for _, st := range old.stages {
		ns := &pipeStage{kind: st.kind, rules: st.rules, review: st.review}
		for _, ag := range st.agents {
			na := copyAgent(ag)
			na.task, na.rules = ag.task, ag.rules
			ns.agents = append(ns.agents, na)
		}
		a.pipe.stages = append(a.pipe.stages, ns)
	}
}

// Setting up.

// addStage asks which kind of step to add after the selected one.
func (a *app) addStage() {
	p := a.pipe
	if len(p.stages) >= maxStages {
		a.message = fmt.Sprintf("A pipeline has at most %d steps.", maxStages)
		return
	}
	var labels []string
	var kinds []int
	for _, k := range addable {
		if k == stReport && p.hasReport() {
			continue
		}
		kind := stageKinds[k]
		labels = append(labels, fmt.Sprintf("%s %-10s %s", kind.icon, kind.name, kind.short))
		kinds = append(kinds, k)
	}
	a.switcher = &switcher{title: "Add a step after " + p.name(p.sel), labels: labels, pick: func(i int) {
		at := p.sel + 1
		switch {
		case kinds[i] == stReport: // Report is last.
			at = len(p.stages)
		case p.hasReport():
			at = min(at, len(p.stages)-1)
		}
		st := newStage(kinds[i])
		if cur := p.stages[p.sel].agents[p.ag]; p.stages[p.sel].kind != stPlan {
			st.agents[0] = copyAgent(cur)
		}
		p.stages = slices.Insert(p.stages, at, st)
		p.sel, p.ag = at, 0
	}}
}

// removable says why step i can't be removed, or "" if it can.
func (p *pipeline) removable(i int) string {
	switch st := p.stages[i]; {
	case st.kind == stPlan:
		return "Plan is always there."
	case st.kind == stImpl && len(p.of(stImpl)) == 1:
		return "A pipeline needs an Implement step."
	}
	return ""
}

func (a *app) removeStage(i int) {
	p := a.pipe
	if why := p.removable(i); why != "" {
		a.message = why
		return
	}
	a.ask("Remove the "+p.name(i)+" step and its agents?", choice{'y', "Remove", func() {
		p.stages = slices.Delete(p.stages, i, i+1)
		p.sel, p.ag = min(i, len(p.stages)-1), 0
	}}, choice{'n', "Cancel", func() {}})
}

// addAgent adds an agent to step i after agent k, with its model and effort, and removeAgent takes
// agent k away.
func (a *app) addAgent(i, k int) {
	p := a.pipe
	st := p.stages[i]
	switch {
	case st.kind == stPlan || st.kind == stReport:
		a.message = p.name(i) + " has one agent."
	case len(st.agents) >= maxAgents:
		a.message = fmt.Sprintf("A step has at most %d agents.", maxAgents)
	default:
		st.agents = slices.Insert(st.agents, k+1, copyAgent(st.agents[k]))
		p.sel, p.ag = i, k+1
	}
}

func (a *app) removeAgent(i, k int) {
	p := a.pipe
	st := p.stages[i]
	if len(st.agents) == 1 {
		a.message = p.name(i) + " needs an agent. To take the whole step away, use the × by its name."
		return
	}
	st.agents = slices.Delete(st.agents, k, k+1)
	p.sel, p.ag = i, min(k, len(st.agents)-1)
}

// of is the steps of a kind.
func (p *pipeline) of(kind int) []int {
	var out []int
	for i, st := range p.stages {
		if st.kind == kind {
			out = append(out, i)
		}
	}
	return out
}

// knownModels is what a running Claude Code said it has, if one has.
func (a *app) knownModels() []string {
	for _, e := range a.sessions.entries {
		if e.chat != nil && len(e.chat.models) > 0 {
			return e.chat.models
		}
	}
	return nil
}

// cycleModel moves an agent's model to the next or previous one its tool has: its default first.
// cycleEffort does the same for its effort.
func (a *app) cycleModel(ag *pipeAgent, delta int) {
	ag.model = cycle(a.providerModels(ag.tool()), ag.model, delta)
}

func (a *app) cycleEffort(ag *pipeAgent, delta int) {
	ag.effort = cycle(a.providerEfforts(ag.tool()), ag.effort, delta)
}

// Running.

func (a *app) startPipeline() {
	p := a.pipe
	if strings.TrimSpace(p.stages[0].rules) == "" {
		a.message = "Give Plan the prompt first: select Plan and write it in Prompt, under the flow."
		return
	}
	if why := a.pipeToolsMissing(); why != "" {
		a.message = why
		return
	}
	a.pipeStage(0, "")
}

// pipeToolsMissing says which tool the pipeline's agents need that isn't installed, or "".
func (a *app) pipeToolsMissing() string {
	for _, st := range a.pipe.stages {
		for _, ag := range st.agents {
			h, ok := a.harness(ag.tool())
			if !ok {
				return "Pipelines need " + ag.tool() + " in the tool list."
			}
			if _, err := exec.LookPath(h.Command); err != nil {
				return ag.tool() + " isn't installed: can't find " + h.Command + ". Pick another provider in its agent's Settings."
			}
		}
	}
	return ""
}

// toolInstalled reports whether a tool can be run.
func (a *app) toolInstalled(tool string) bool {
	h, ok := a.harness(tool)
	return ok && findTool(h.Command) != ""
}

// extrasFor is the skills and plugins installed for a tool, read once per pipeline.
func (p *pipeline) extrasFor(tool string) (skills, plugins []string) {
	got, ok := p.extras[tool]
	if !ok {
		got = [2][]string{providerSkills(tool, p.dir), providerPlugins(tool, p.dir)}
		p.extras[tool] = got
	}
	return got[0], got[1]
}

// pipeSend sends each agent of a step its message, starting the agents the first time.
func (a *app) pipeSend(i int, msg func(k int, ag *pipeAgent, first bool) string) {
	p := a.pipe
	p.review = nil
	p.state, p.run, p.sel, p.ag, p.scroll = pipeRunning, i, i, 0, 0
	if p.focus != pfChat {
		p.focus = pfFlow
	}
	continuing := p.continuing && len(p.halted) > 0
	for k, ag := range p.stages[i].agents {
		if continuing && (ag.e == nil || !p.halted[ag.e]) { // It had finished: its answer stands.
			continue
		}
		first := ag.e == nil
		if first {
			if ag.e = a.pipeThread(p.agentName(i, k), p.stages[i].kind, ag); ag.e == nil {
				a.pipeStop()
				return
			}
		}
		ag.e.lean = p.leanArgs(p.stages[i].kind, ag)
		if ag.e.chat == nil && !a.pipeWake(ag.e) || !a.unpark(ag.e) { // Started, or again after it was stopped.
			a.pipeStop()
			return
		}
		p.busy[ag.e] = true
		text := msg(k, ag, first)
		switch {
		case first:
			text += ag.uses()
		case p.continuing:
			text = "The pipeline was paused while you worked. Go on where you left off, and finish what you were asked, ending your reply as you were asked to."
		}
		a.sendChat(ag.e.chat, text)
	}
	if p.continuing {
		clear(p.halted)
	}
}

// table is the pipeline's permission table: its choice's, or Personalize's.
func (p *pipeline) table() map[string]string {
	if p.perm == permCustom {
		return maps.Clone(p.custom)
	}
	return permPreset(p.perm)
}

// permsFor is the table for an agent of a kind of step. Plan and Report change no files, whatever the
// pipeline allows.
func (p *pipeline) permsFor(kind int) map[string]string {
	m := p.table()
	if kind == stPlan || kind == stReport {
		for _, k := range []string{catEdit, catDelete, catOutside, catCommit, catPush, catDatabase, catInstall} {
			m[k] = deny
		}
	}
	return m
}

// pipeThread starts a thread for an agent, leaving the pipeline shown.
func (a *app) pipeThread(name string, kind int, ag *pipeAgent) *sessionEntry {
	id, err := session.NewID()
	if err != nil {
		a.message = err.Error()
		return nil
	}
	e := &sessionEntry{}
	e.ID, e.Name, e.Harness, e.Dir, e.Created, e.Mode = id, "Pipeline "+name, ag.tool(), a.pipe.dir, time.Now(), "default"
	e.Headless = ag.tool() != "Claude Code"
	e.Pipeline, e.PipeTitle = a.pipe.id, a.pipe.title()
	e.Model, e.Effort, e.Approve, e.Perms = ag.model, ag.effort, permCustom, encodePerms(a.pipe.permsFor(kind))
	e.lean = a.pipe.leanArgs(kind, ag)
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
		a.message = "Pipelines need " + e.Harness + " in the tool list."
		return false
	}
	return a.wakeChat(e, h, "")
}

// pipeDone is told when a thread's turn ends. It reports whether the thread is a pipeline agent that
// was working for it.
func (a *app) pipeDone(e *sessionEntry) bool {
	p := a.pipe
	if p != nil && p.halted[e] { // Stopped by Pause now: it goes on when the pipeline resumes.
		return true
	}
	if p == nil || !p.busy[e] {
		return false
	}
	delete(p.busy, e)
	if len(p.busy) == 0 && p.state == pipeRunning {
		a.pipeNext()
	}
	return true
}

// pipeNext goes on once every agent of the working step has answered.
func (a *app) pipeNext() {
	p := a.pipe
	i := p.run
	st := p.stages[i]
	st.out = replies(st)
	for _, ag := range st.agents { // Done: their tools are stopped, and start again if the step runs again.
		if ag.e != nil {
			ag.e.parkChat()
		}
	}
	switch st.kind {
	case stReport:
		p.state, p.sel, p.ag, p.pausing = pipeDone, i, 0, false
		a.parkPipeline()
		a.savePipeline()
		a.pipeTell("The pipeline's report is ready.")
		return
	case stTest:
		p.failed = 0
		for _, ag := range st.agents {
			if !passed(ag.reply()) {
				p.failed++
			}
		}
	}
	// The user decides after the plan, after a step that's reviewed, after failed tests, and once the
	// work is done; otherwise the next step starts.
	if st.kind == stPlan || st.review || p.failed > 0 && st.kind == stTest || p.lastWork(i) {
		a.pipeGo(i, "", true)
		return
	}
	a.pipeGo(i+1, "", false)
}

// implFor is the Implement step that fixes what step i found: the last one before it, or the first.
func (p *pipeline) implFor(i int) int {
	impls := p.of(stImpl)
	for _, j := range slices.Backward(impls) {
		if j < i {
			return j
		}
	}
	return impls[0]
}

// pipeDecide asks the user what's next, in a review over the flow that shows what the step did: the
// plan, a reviewed step's work, failed tests, or the finished work. Esc leaves it for later, and d in
// the pipeline opens it again.
func (a *app) pipeDecide() {
	p := a.pipe
	i := p.run
	st := p.stages[i]
	p.state = pipeDeciding
	first := p.of(stImpl)[0]
	pause := choice{'p', "Pause", func() { a.pausePipeline(true) }}
	stop := choice{'s', "Stop", a.pipeStop}
	note := func(label, help string, then func(string)) choice {
		return choice{'n', label, func() { a.askText("A note for the agents", help, "", then) }}
	}
	finish := func() { // After the last step that works: the report, or the end.
		if p.hasReport() {
			a.pipeStage(len(p.stages)-1, "")
			return
		}
		p.state, p.sel, p.ag, p.pausing = pipeDone, i, 0, false
		a.parkPipeline()
		a.savePipeline()
		a.pipeTell("The pipeline is done.")
	}
	next := func() {
		if p.lastWork(i) {
			finish()
		} else {
			a.pipeStage(i+1, "")
		}
	}
	rv := &pipeReview{step: i}
	switch {
	case st.kind == stPlan:
		a.pipeTell("The plan is ready for you to approve.")
		rv.title = "The plan is ready. Read it, then approve it to start, edit it, or have it planned again."
		rv.choices = []choice{
			{'a', "Approve", func() { a.pipeStage(1, "") }},
			{'e', "Edit", a.editPlan},
			{'r', "Re-roll", func() { a.pipeStage(0, "") }},
			note("Re-roll with a note…", "Told to the planner with the re-roll, like \"one page per agent\".", func(n string) { a.pipeStage(0, n) }),
			pause, stop}
	case st.kind == stTest && p.failed > 0:
		a.pipeTell("The tests failed.")
		back := p.implFor(i)
		rv.title = fmt.Sprintf("%d of %d agents of %s found problems. Send their reports back to %s?", p.failed, len(st.agents), p.name(i), p.name(back))
		rv.choices = []choice{
			{'c', "Correct", func() { a.pipeStage(back, "The tests failed. Fix what they found:\n\n"+st.out) }},
			{'g', "Go on anyway", next}, pause, stop}
	case p.lastWork(i):
		a.pipeTell("The work is ready for your review.")
		rv.title = "The work went through every step. " + either(p.hasReport(), "Approve it for the report?", "Approve it to finish?")
		rv.choices = []choice{
			{'a', "Approve", finish},
			{'r', "Re-roll", func() { a.pipeStage(first, "Improve the implementation where you can.") }},
			note("Re-roll with a note…", "Told to the implementers with the re-roll, like \"keep it in one file\".", func(n string) { a.pipeStage(first, n) }),
			pause, stop}
	default: // A step the user asked to review.
		a.pipeTell(p.name(i) + " is ready for your review.")
		rv.title = p.name(i) + " is done. Check its work, then go on to " + p.name(i+1) + ", or have it done again."
		rv.choices = []choice{
			{'a', "Approve", next},
			note("Redo with a note…", "Told to "+p.name(i)+"'s agents, like \"the second page needs a footer\".", func(n string) { a.pipeStage(i, n) }),
			pause, stop}
	}
	p.review = rv
	p.sel, p.ag, p.focus, a.tabFocused = i, 0, pfFlow, true
}

// editPlan opens the plan to change it before it's approved: what's saved is what the agents get.
func (a *app) editPlan() {
	p := a.pipe
	plan := p.stages[0]
	p.review = nil
	a.askText("Edit the plan", "Change what the agents are told. Ctrl+S saves it, and the plan is shown again to approve.", plan.out, func(t string) {
		if strings.TrimSpace(t) != "" {
			plan.out = t
			plan.agents[0].last = t
		}
		a.pipeDecide()
	})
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
	clear(p.halted)
	a.parkPipeline()
	p.review = nil
	p.state, p.pausing, p.resume = pipeStopped, false, nil
	a.savePipeline()
	a.message = "The pipeline stopped. Its threads are still in the sidebar."
}

// parkPipeline stops every agent's tool, freeing its memory. Their chats stay, and the pipeline starts
// a tool again when it sends its agent something.
func (a *app) parkPipeline() {
	for _, st := range a.pipe.stages {
		for _, ag := range st.agents {
			if ag.e != nil {
				ag.e.parkChat()
			}
		}
	}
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
		if p.state == pipePaused {
			a.message = "The paused pipeline is kept: ◆ › Pipeline brings it back."
		}
	}
	if p.state != pipeRunning && p.state != pipeDeciding {
		done()
		return
	}
	a.ask("The pipeline is running, and closing stops it. Its threads stay in the sidebar. Pause keeps it to go on later.",
		choice{'p', "Pause and close", func() {
			a.pausePipeline(true)
			done()
		}},
		choice{'c', "Stop and close", done}, choice{'k', "Keep running", func() {}})
}

// The steps' messages. Each agent gets the whole brief the first time, and what changed after.

// pipeStage runs step i.
func (a *app) pipeStage(i int, note string) {
	p := a.pipe
	st := p.stages[i]
	task := "The task: " + p.stages[0].rules
	plan := "\n\nThe plan:\n\n" + p.stages[0].out
	n := len(st.agents)
	focus := func(ag *pipeAgent) string { return either(ag.task == "", "", ": "+ag.task) }
	switch st.kind {
	case stPlan:
		a.pipeSend(i, func(_ int, _ *pipeAgent, first bool) string {
			if !first {
				return "Plan it again, differently, with the same headings: a \"## Step n: Name\" for every step after Plan, a \"### Shared\" under a step of several agents, and a \"### Agent k\" for each of its agents. Split each step so its agents can work at the same time." + noted(note)
			}
			return a.planBrief() + noted(note)
		})
	case stImpl:
		a.pipeSend(i, func(k int, ag *pipeAgent, first bool) string {
			if !first {
				return "Another round on your part:\n\n" + note + "\n\nWhen you're done, sum up what you changed in a few lines."
			}
			part, parts := p.part(i, k)
			yours := fmt.Sprintf("Your part is \"Part %d\"%s. If the plan has no parts, take the %d%s share of it.", part, focus(ag), part, ordinal(part))
			if mine := p.planFor(i, k); mine != "" {
				yours = "Your instructions, from the plan (" + p.planHeading(i, k) + "):\n\n" + mine + either(ag.task == "", "", "\n\nYour task, from the user: "+ag.task)
			}
			return fmt.Sprintf("You are implementation agent %d of %d in a pipeline. The others work in this folder at the same time, so change only what your part needs.\n\n", part, parts) +
				task + p.planContext(i, k) + p.before(i) + "\n\n" + yours +
				agentRules(st, ag) + noted(note) +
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
			checks += rules("Your constraints", ag.rules)
			checks += p.fromPlan(i, k)
			return fmt.Sprintf("You are test agent %d of %d in a pipeline. Don't change the project's code: test it. You may add test files.\n\n", k+1, n) +
				task + p.before(i) + checks + end
		})
	case stOptimize:
		a.pipeSend(i, func(k int, ag *pipeAgent, first bool) string {
			if !first {
				return "The implementation changed. Look again for what can be made faster, smaller or simpler. What changed:\n\n" + p.stages[p.implFor(i)].out +
					"\n\nWhen you're done, sum up what you changed in a few lines."
			}
			focus := ""
			switch {
			case ag.task != "":
				focus = " Your focus: " + ag.task + "."
			case n > 1:
				focus = fmt.Sprintf(" Share the work with the other optimization agents: take the %d%s thing worth improving, then every %d%s after it.", k+1, ordinal(k+1), n, ordinal(n))
			}
			return fmt.Sprintf("You are optimization agent %d of %d in a pipeline. Make what was built faster, smaller and simpler, without changing what it does. The others work in this folder at the same time, so change only what your part needs.", k+1, n) +
				focus + "\n\n" +
				task + p.planContext(i, k) + p.before(i) + p.fromPlan(i, k) + agentRules(st, ag) +
				"\n\nWhen you're done, sum up what you changed in a few lines, and why it's better."
		})
	case stDocs:
		a.pipeSend(i, func(k int, ag *pipeAgent, first bool) string {
			if !first {
				return "The implementation changed. Bring your documentation up to date. What changed:\n\n" + p.stages[p.implFor(i)].out
			}
			return fmt.Sprintf("You are documentation agent %d of %d in a pipeline. Document what was built; change no code.", k+1, n) +
				either(ag.task == "", "", " Your part: "+ag.task) + "\n\n" +
				task + p.planContext(i, k) + p.before(i) + p.fromPlan(i, k) + agentRules(st, ag) + "\n\nWhen you're done, list the files you wrote."
		})
	case stReport:
		a.pipeSend(i, func(_ int, ag *pipeAgent, _ bool) string {
			return "You are the reporting agent of a pipeline. Change no files. Write the final report for the user: what was asked, the plan, what changed and where, the test results, any optimizations, the documentation, and anything left open.\n\n" +
				task + plan + p.before(i) + agentRules(st, ag)
		})
	}
}

// planBrief is the planning agent's brief: the task, and the pipeline it plans for, step by step and
// agent by agent, so the plan gives each of them its instructions.
func (a *app) planBrief() string {
	p := a.pipe
	parts, focused := p.parts()
	return "You are the planning agent of a pipeline. Don't change any files: read what you need, then write a plan.\n\n" +
		"The task: " + p.stages[0].rules + "\n\n" +
		"The pipeline your plan is for. Its steps run in this order, and the agents of a step work at the same time, in this folder:\n\n" +
		a.pipeStructure() + "\n" +
		"Write the plan for exactly this pipeline. After a short overview, give every step after Plan a heading \"## Step n: Name\", with its number and name as above. " +
		"Under a step with more than one agent, first write \"### Shared\": what its agents agree on before they start, so they can work at the same time without waiting for each other or clashing: " +
		"the files each one owns, the names, paths, interfaces, data shapes and styles they share, and which agent creates anything shared (the others use it as described, and don't change it). " +
		"Then a heading \"### Agent k\" for each of its agents, with that agent's instructions: what to do, which files are its own, and what it hands on to the next step. " +
		"Report needs no instructions.\n\n" +
		fmt.Sprintf("Split the implementation into %d part(s), one per implementation agent, that can be built at the same time: ", parts) +
		"give each agent a piece of its own, such as one page each of a two-page website, or the API and the screen that uses it, with the files it alone changes. " +
		"Where one piece needs another, settle what they share in the step's Shared section (the shared layout, the API's routes and fields), so neither has to wait for the other. " +
		"Only where the work truly can't be split without clashing, say so in the overview, give one agent the work the others depend on, and give the others what can be done alongside it, or checks of the result. " +
		"In the other steps, split the work the same way: each test agent its own checks, each optimization agent its own files or concern, and each documentation agent its own documents. " +
		"You give every agent its task: the user sets up only the pipeline's shape, so each agent does exactly what its \"### Agent k\" section says, and nothing else is told to it. " +
		"Where the user gave step or agent constraints, keep to them: they're the user's, not yours to change." +
		either(focused == "", "", "\n\nThe user gave some implementation parts a focus:\n"+focused)
}

// pipeStructure is the pipeline as the planner is told it: each step, what it's for, its constraints,
// and each of its agents' tool, model, effort and task.
func (a *app) pipeStructure() string {
	p := a.pipe
	var b strings.Builder
	for i, st := range p.stages {
		fmt.Fprintf(&b, "%d. %s: %s", i+1, p.name(i), stageKinds[st.kind].does)
		if st.kind != stPlan && strings.TrimSpace(st.rules) != "" {
			fmt.Fprintf(&b, " Step constraints: %s", flatten(st.rules))
		}
		b.WriteString("\n")
		if st.kind == stPlan || st.kind == stReport {
			continue
		}
		for k, ag := range st.agents {
			fmt.Fprintf(&b, "   - Agent %d: %s, %s model", k+1, ag.tool(), a.modelLabel(ag.tool(), ag.model))
			if ag.effort != "" {
				fmt.Fprintf(&b, ", %s effort", ag.effort)
			}
			if st.kind == stImpl {
				part, _ := p.part(i, k)
				fmt.Fprintf(&b, ", Part %d", part)
			}
			if ag.task != "" {
				fmt.Fprintf(&b, ". Its task: %s", flatten(ag.task))
			}
			if strings.TrimSpace(ag.rules) != "" {
				fmt.Fprintf(&b, ". Agent constraints: %s", flatten(ag.rules))
			}
			b.WriteString("\n")
		}
	}
	return b.String()
}

func flatten(s string) string { return strings.Join(strings.Fields(s), " ") }

// planContext is the plan as an agent's brief gives it. An agent with its own instructions in the plan,
// which its brief gives too, gets the overview for context, not every other agent's instructions as
// well: each agent reads its brief again with every request it makes. Without its own, the whole plan.
func (p *pipeline) planContext(i, k int) string {
	if p.planFor(i, k) == "" {
		return "\n\nThe plan:\n\n" + p.stages[0].out
	}
	var overview []string
	for _, line := range strings.Split(p.stages[0].out, "\n") {
		if planStep.MatchString(strings.TrimSpace(line)) {
			break
		}
		overview = append(overview, line)
	}
	if o := strings.TrimSpace(strings.Join(overview, "\n")); o != "" {
		return "\n\nThe plan's overview:\n\n" + o
	}
	return ""
}

// planHeading is the heading of step i, agent k's instructions in the plan.
func (p *pipeline) planHeading(i, k int) string {
	return fmt.Sprintf("Step %d: %s, Agent %d", i+1, p.name(i), k+1)
}

// fromPlan is step i, agent k's instructions from the plan, for its brief, or "".
func (p *pipeline) fromPlan(i, k int) string {
	if mine := p.planFor(i, k); mine != "" {
		return "\n\nYour instructions, from the plan (" + p.planHeading(i, k) + "):\n\n" + mine
	}
	return ""
}

var (
	planStep   = regexp.MustCompile(`(?i)^#{1,3}\s*(?:\*\*)?\s*step\s+(\d+)\b`)
	planAgent  = regexp.MustCompile(`(?i)^#{2,4}\s*(?:\*\*)?\s*agent\s+(\d+)\b`)
	planShared = regexp.MustCompile(`(?i)^#{2,4}\s*(?:\*\*)?\s*shared\b`)
)

// planFor is what the plan says for step i's agent k: what's under its "### Agent k", in its
// "## Step n". A step with one agent may have no agent heading: then it's the whole step. "" when
// the plan has no such section.
func (p *pipeline) planFor(i, k int) string {
	var step, agent, shared []string
	inStep, inAgent, inShared, sawAgent := false, false, false, false
	for _, line := range strings.Split(p.stages[0].out, "\n") {
		trimmed := strings.TrimSpace(line)
		if m := planStep.FindStringSubmatch(trimmed); m != nil && !planAgent.MatchString(trimmed) {
			if inStep {
				break
			}
			inStep = m[1] == strconv.Itoa(i+1)
			continue
		}
		if !inStep {
			continue
		}
		if planShared.MatchString(trimmed) {
			inShared, inAgent = true, false
			continue
		}
		if m := planAgent.FindStringSubmatch(trimmed); m != nil {
			sawAgent, inShared = true, false
			if inAgent {
				inAgent = false
				break
			}
			inAgent = m[1] == strconv.Itoa(k+1)
			continue
		}
		step = append(step, line)
		switch {
		case inAgent:
			agent = append(agent, line)
		case inShared:
			shared = append(shared, line)
		}
	}
	switch {
	case len(agent) > 0:
		mine := strings.TrimSpace(strings.Join(agent, "\n"))
		if both := strings.TrimSpace(strings.Join(shared, "\n")); both != "" {
			mine = "What this step's agents share (keep to it, and change only your own files):\n" + both + "\n\nYour own part:\n" + mine
		}
		return mine
	case !sawAgent && len(p.stages[i].agents) == 1:
		return strings.TrimSpace(strings.Join(step, "\n"))
	}
	return ""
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

// part is agent k of step i's part number, counting through every Implement step, and how many there are.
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

// before is what the steps between Plan and step i said.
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

// agentRules is the constraints an agent follows: its step's, and then its own.
func agentRules(st *pipeStage, ag *pipeAgent) string {
	return rules("Step constraints", st.rules) + rules("Your constraints", ag.rules)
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

// replies is what a step's agents said, one after the other.
func replies(st *pipeStage) string {
	if len(st.agents) == 1 {
		return st.agents[0].reply()
	}
	var out []string
	for _, ag := range st.agents {
		out = append(out, "### "+ag.e.Name+"\n\n"+ag.reply())
	}
	return strings.Join(out, "\n\n")
}

// passed reads a test agent's verdict, from its last line.
func passed(reply string) bool {
	lines := strings.Split(strings.TrimSpace(reply), "\n")
	last := strings.ToUpper(strings.Trim(lines[len(lines)-1], " *_`#>"))
	return strings.HasPrefix(last, "VERDICT: PASS")
}
