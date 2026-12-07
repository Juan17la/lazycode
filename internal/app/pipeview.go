package app

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Juan17la/lazycode/internal/keymap"
	"github.com/gdamore/tcell/v2"
	"github.com/mattn/go-runewidth"
)

// The pipeline's screen: a header, the flow of steps and agents, and three panels under it for the
// selected agent. While it's set up, the panels are its settings (changed in place with ←→, not in
// pickers), the skills and plugins it uses, and the text to write: the prompt, or the step's
// constraints and the agent's task. While it runs, the last panel is the agent's chat, where its
// questions are answered and messages sent. Tab goes from one to the next, and Esc back to the flow.

// cur is the selected agent.
func (p *pipeline) cur() *pipeAgent { return p.stages[p.sel].agents[p.ag] }

// hasTask reports whether the selected step's agents each take a task. Plan's is the prompt, and
// Report sums up the rest.
func (p *pipeline) hasTask() bool {
	k := p.stages[p.sel].kind
	return k != stPlan && k != stReport
}

// written is the constraints the Constraints panel writes: the selected agent's own, or its step's
// (Plan's prompt, for Plan).
func (p *pipeline) written() *string {
	if p.own && p.hasTask() {
		return &p.cur().rules
	}
	return &p.stages[p.sel].rules
}

// ownRules switches the Constraints panel between the step's constraints and the selected agent's.
func (a *app) ownRules(own bool) {
	p := a.pipe
	if !p.hasTask() || p.state != pipeSetup {
		return
	}
	p.own = own
	a.pipeFocus(pfText)
}

// title is what the pipeline is called: the start of its prompt.
func (p *pipeline) title() string {
	first, _, _ := strings.Cut(strings.TrimSpace(p.stages[0].rules), "\n")
	if first == "" {
		return "New pipeline"
	}
	return runewidth.Truncate(first, 40, "…")
}

// focusOrder is where Tab goes, in turn.
func (p *pipeline) focusOrder() []int {
	if p.state != pipeSetup {
		return []int{pfFlow, pfChat}
	}
	return []int{pfFlow, pfSettings, pfSkills, pfText}
}

// pipeFocus gives the keys to part of the pipeline, starting the text there if it's a field.
func (a *app) pipeFocus(f int) {
	p := a.pipe
	a.tabFocused = true
	if f == pfTask && !p.hasTask() {
		f = pfText
	}
	p.focus = f
	switch f {
	case pfText:
		p.field = newField(*p.written())
	case pfTask:
		p.field = newField(p.cur().task)
	}
}

// pipeSelect selects agent k of step i, giving the keys back to the flow.
func (a *app) pipeSelect(i, k int) {
	p := a.pipe
	a.tabFocused = true
	p.sel, p.ag, p.scroll, p.focus = i, k, 0, pfFlow
}

// newPipelineAsk starts a fresh pipeline, asking first if this one would be lost.
func (a *app) newPipelineAsk() {
	p := a.pipe
	fresh := func() {
		if p.state == pipeRunning || p.state == pipeDeciding {
			a.pipeStop()
		}
		a.pipe = a.freshPipeline()
		a.savePipeline() // Forgets a paused one this replaces.
		a.tabFocused = true
	}
	switch {
	case p.state == pipeRunning || p.state == pipeDeciding || p.state == pipePaused:
		a.ask("Start a new pipeline? This one stops for good, and its threads stay in the sidebar.", choice{'y', "New pipeline", fresh}, choice{'n', "Cancel", func() {}})
	case p.state == pipeSetup && strings.TrimSpace(p.stages[0].rules) != "":
		a.ask("Start a new pipeline? This one's prompt and settings go.", choice{'y', "New pipeline", fresh}, choice{'n', "Cancel", func() {}})
	default:
		fresh()
	}
}

// pipePaste puts pasted text where the pipeline's keys are going: a field, or the line to an agent.
func (a *app) pipePaste(text string) {
	p := a.pipe
	switch {
	case (p.focus == pfText || p.focus == pfTask) && p.state == pipeSetup:
		p.field.insert(text)
		if p.focus == pfText {
			*p.written() = p.field.String()
		} else {
			p.cur().task = p.field.String()
		}
	case p.focus == pfChat:
		p.say.insert(strings.ReplaceAll(strings.ReplaceAll(text, "\r", " "), "\n", " "))
	default:
		a.message = "Not pasted: click the prompt, a field or the chat first."
	}
}

// Keys.

func (a *app) pipeKey(ev *tcell.EventKey) {
	p := a.pipe
	name := keymap.Name(ev)
	if strings.HasPrefix(name, "alt+") && name != "alt+enter" {
		if action := a.keys.Lookup(keymap.Global, name); action != "" {
			a.do(action)
		}
		return
	}
	switch name {
	case "tab", "shift+tab":
		order := p.focusOrder()
		at := max(0, slices.Index(order, p.focus))
		a.pipeFocus(order[(at+pick(name == "tab", 1, len(order)-1))%len(order)])
		return
	case "esc":
		if p.focus != pfFlow {
			p.focus = pfFlow
			return
		}
	}
	if p.review != nil && p.state == pipeDeciding && p.focus == pfFlow && a.reviewKey(name) {
		return
	}
	switch p.focus {
	case pfText, pfTask:
		if p.focus == pfText && name == "ctrl+t" {
			a.ownRules(!p.own)
			return
		}
		if p.state == pipeSetup && p.field.edit(ev) {
			if p.focus == pfText {
				*p.written() = p.field.String()
			} else {
				p.cur().task = p.field.String()
			}
		}
		return
	case pfSettings:
		a.pipeSettingsKey(name)
		return
	case pfSkills:
		a.pipeSkillsKey(name)
		return
	case pfChat:
		a.pipeChatKey(ev, name)
		return
	}
	a.pipeFlowKey(name)
}

// pipeFlowKey is a key while the flow has them: moving between steps and agents, and what's quickest
// to change from there.
func (a *app) pipeFlowKey(name string) {
	p := a.pipe
	if i, k := p.asking(); i >= 0 && p.state == pipeRunning && (name == "y" || name == "a" || name == "n") {
		p.sel, p.ag = i, k
		e := p.cur().e
		if it := e.chat.pendingApproval(); it.questions != nil {
			a.pipeFocus(pfChat)
			a.message = "It asks a question: answer it in the chat panel, with a number or by typing."
		} else {
			a.answerTool(e, it, name != "n", name == "a")
		}
		return
	}
	st := p.stages[p.sel]
	ag := p.cur()
	setup := p.state == pipeSetup
	if !setup && (len(name) == 1 && strings.Contains("+=-cmeaA", name) || name == "delete" || name == "backspace") {
		a.message = "Steps and agents are set before the pipeline runs."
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
		p.scroll = max(0, p.scroll+pick(name == "pgup", 10, -10))
	case "enter":
		switch {
		case setup:
			a.pipeFocus(pfText)
		case ag.e != nil:
			a.openEntry(ag.e)
		default:
			a.message = "That agent hasn't started yet."
		}
	case "c":
		a.pipeFocus(pfText)
	case "m":
		a.cycleModel(ag, 1)
	case "e":
		a.cycleEffort(ag, 1)
	case "+", "=":
		a.addAgent(p.sel, p.ag)
	case "-":
		a.removeAgent(p.sel, p.ag)
	case "a", "A":
		a.addStage()
	case "delete", "backspace":
		a.removeStage(p.sel)
	case "x":
		switch p.state {
		case pipeSetup:
			a.removeStage(p.sel)
		case pipeRunning, pipeDeciding, pipePaused:
			a.ask("Stop the pipeline for good? Its agents are interrupted, and their threads stay. Pause (p) keeps it to go on later.",
				choice{'y', "Stop", a.pipeStop}, choice{'n', "Cancel", func() {}})
		}
	case "p":
		switch p.state {
		case pipeSetup:
			p.perm = cycle(permChoices, p.perm, 1)
		case pipePaused:
			a.resumePipeline()
		default:
			a.pausePipeline(p.pausing) // Once waits for the step to end, twice is at once.
		}
	case "r":
		if setup {
			a.startPipeline()
		}
	case "d":
		if p.state == pipeDeciding {
			a.pipeDecide()
		}
	case "n":
		if p.state == pipeDone || p.state == pipeStopped {
			a.renewPipeline()
		}
	}
}

// The rows of the Settings panel.
const (
	setProvider = iota
	setModel
	setEffort
	setAgents
	setReview
	setPerm
	setLimit
	setContext
	setRows
)

func (a *app) pipeSettingsKey(name string) {
	p := a.pipe
	switch name {
	case "up", "down":
		p.setRow = (p.setRow + pick(name == "up", setRows-1, 1)) % setRows
	case "left", "right":
		a.pipeChange(p.setRow, pick(name == "left", -1, 1))
	case "enter", " ", "space":
		a.pipeDropSetting(p.setRow)
	}
}

func contextLabel(full bool) string { return either(full, "full", "lean, saves tokens") }

// pipeChange moves a setting of the selected agent to its next value, or the one before.
func (a *app) pipeChange(row, delta int) {
	p := a.pipe
	ag := p.cur()
	switch row {
	case setProvider:
		a.setProvider(ag, cycle(a.pipeProviders(), ag.tool(), delta))
	case setModel:
		ag.model = cycle(a.providerModels(ag.tool()), ag.model, delta)
	case setEffort:
		ag.effort = cycle(a.providerEfforts(ag.tool()), ag.effort, delta)
	case setAgents:
		if delta > 0 {
			a.addAgent(p.sel, p.ag)
		} else {
			a.removeAgent(p.sel, p.ag)
		}
	case setReview:
		if st := p.stages[p.sel]; st.kind != stPlan && st.kind != stReport {
			st.review = !st.review
		}
	case setPerm:
		p.perm = cycle(permChoices, p.perm, delta)
	case setLimit:
		p.limit = cycle(limitChoices, p.limit, delta)
	case setContext:
		p.full = !p.full
	}
}

// setProvider makes an agent another tool. Its model and effort go back to that tool's defaults, and
// it keeps only the skills and plugins that tool has too.
func (a *app) setProvider(ag *pipeAgent, tool string) {
	if ag.tool() == tool {
		return
	}
	ag.provider = either(tool == "Claude Code", "", tool)
	ag.model, ag.effort = "", ""
	skills, plugins := a.pipe.extrasFor(tool)
	ag.skills = slices.DeleteFunc(ag.skills, func(s string) bool { return !slices.Contains(skills, s) })
	ag.plugins = slices.DeleteFunc(ag.plugins, func(s string) bool { return !slices.Contains(plugins, s) })
	if !a.toolInstalled(tool) {
		a.message = tool + " isn't installed here: the pipeline won't run until it is, or another provider is picked."
	}
}

// pipeDrop opens a small menu of choices under a place in the panels.
func (a *app) pipeDrop(spot string, items []menuItem) {
	r := a.pipe.spots[spot]
	y := r.y + 1
	if _, sh := a.screen.Size(); y+len(items)+2 > sh { // No room under it: over it.
		y = max(0, r.y-len(items)-2)
	}
	a.menu = &openMenu{group: -1, x: r.x, y: y, items: items}
	for i, item := range items {
		if item.checked != nil && item.checked(a) {
			a.menu.sel = i
		}
	}
	a.menu.settle(1)
}

// pick is a menu item that's ticked when it's the current choice.
func pickItem(label string, current bool, run func()) menuItem {
	return menuItem{label: label, run: run, checked: func(*app) bool { return current }}
}

// pipeDropSetting opens the menu of choices for a row of Settings.
func (a *app) pipeDropSetting(row int) {
	p := a.pipe
	ag := p.cur()
	st := p.stages[p.sel]
	tool := ag.tool()
	p.focus, p.setRow, a.tabFocused = pfSettings, row, true
	var items []menuItem
	switch row {
	case setProvider:
		for _, t := range a.pipeProviders() {
			items = append(items, pickItem(t, tool == t, func() { a.setProvider(ag, t) }))
		}
		if !a.toolInstalled(tool) {
			items = append(items, pickItem(tool+"  (not installed)", true, func() {}))
		}
		if len(items) == 0 || len(items) == 1 && !a.toolInstalled(tool) {
			items = append(items, menuItem{}, menuItem{label: "No AI tools found: install Claude Code, Codex, OpenCode, Gemini CLI…", run: func() {}})
		}
	case setModel:
		models := a.providerModels(tool)
		for _, m := range models {
			items = append(items, pickItem(either(m == "", tool+"'s default", a.modelLabel(tool, m)), ag.model == m, func() { ag.model = m }))
		}
		if ag.model != "" && !slices.Contains(models, ag.model) {
			items = append(items, pickItem(a.modelLabel(tool, ag.model), true, func() {}))
		}
		if tool == "OpenCode" && p.models["OpenCode"] == nil {
			items = append(items, menuItem{label: "Asking OpenCode for its models…", run: func() {}})
		}
		items = append(items, menuItem{}, menuItem{label: "Other…", run: func() {
			a.askText("Model for "+p.agentName(p.sel, p.ag), "The model's name as "+tool+" takes it"+
				either(tool == "OpenCode", ", like provider/model.", ".")+" Ctrl+S saves.", ag.model, func(t string) { ag.model = t })
		}})
	case setEffort:
		for _, e := range a.providerEfforts(tool) {
			items = append(items, pickItem(either(e == "", tool+"'s default", e), ag.effort == e, func() { ag.effort = e }))
		}
		if tool == "OpenCode" {
			items = append(items, menuItem{}, menuItem{label: "Sent as the model's variant (model#high): one it lacks is refused", run: func() {}})
		}
	case setAgents:
		if !p.hasTask() {
			a.message = p.name(p.sel) + " has one agent."
			return
		}
		for n := 1; n <= menuAgents; n++ {
			items = append(items, pickItem(fmt.Sprintf("%d agent%s", n, either(n > 1, "s", "")), len(st.agents) == n, func() { a.setAgents(p.sel, n) }))
		}
		if n := len(st.agents); n > menuAgents {
			items = append(items, pickItem(fmt.Sprintf("%d agents", n), true, func() {}))
		}
		items = append(items, menuItem{}, menuItem{label: "Other…", run: func() {
			a.askText("Agents for "+p.name(p.sel), fmt.Sprintf("How many agents %s has, from 1 to %d. Ctrl+S saves.", p.name(p.sel), maxAgents),
				fmt.Sprint(len(st.agents)), func(t string) {
					n, err := strconv.Atoi(strings.TrimSpace(t))
					if err != nil || n < 1 || n > maxAgents {
						a.message = fmt.Sprintf("Agents: a number from 1 to %d.", maxAgents)
						return
					}
					a.setAgents(p.sel, n)
				})
		}})
	case setReview:
		if !p.hasTask() {
			a.message = either(st.kind == stPlan, "The plan is always shown to you to approve.", "Report is the end: nothing comes after it to wait for.")
			return
		}
		items = append(items,
			pickItem("Review its work before the next step", st.review, func() { st.review = true }),
			pickItem("Go straight on", !st.review, func() { st.review = false }))
	case setPerm:
		for _, c := range permChoices[:3] {
			items = append(items, pickItem(permLabel(c)+either(c == permAsk, " (default)", ""), p.perm == c, func() { p.perm = c }))
		}
		items = append(items, pickItem("Personalize…", p.perm == permCustom, func() {
			if p.perm != permCustom {
				p.custom = p.table() // Starts from the choice it was.
				p.perm = permCustom
			}
			a.pipeDropPerms(0)
		}))
		if why := cantAsk(tool); why != "" {
			items = append(items, menuItem{}, menuItem{label: why, run: func() {}})
		}
	case setLimit:
		for _, n := range limitChoices {
			items = append(items, pickItem(limitLabel(n)+either(n == defaultLimit, " (default)", ""), p.limit == n, func() { p.limit = n }))
		}
		items = append(items, menuItem{}, menuItem{label: "Of Claude Code's plan limit, the fuller of 5 hours and the week", run: func() {}})
	case setContext:
		items = append(items,
			pickItem(contextLabel(false)+" (default)", !p.full, func() { p.full = false }),
			pickItem(contextLabel(true), p.full, func() { p.full = true }),
			menuItem{},
			menuItem{label: "Lean: no MCP servers or sub-agents, only the tools each step uses. Claude Code only.", run: func() {}})
	}
	a.pipeDrop(fmt.Sprintf("set%d", row), items)
}

// pipeDropPerms opens Personalize: each kind of call, allowed, asked about or denied. Picking one
// moves it to the next, and the menu stays, on it, until Esc.
func (a *app) pipeDropPerms(sel int) {
	p := a.pipe
	var items []menuItem
	for i, k := range permKinds {
		v := either(p.custom[k.key] == "", ask, p.custom[k.key])
		mark := map[string]string{allow: "✓ allow", ask: "? ask", deny: "✗ deny"}[v]
		items = append(items, menuItem{label: fmt.Sprintf("%-36s %s", k.label, mark), run: func() {
			p.custom[k.key] = cycle([]string{allow, ask, deny}, v, 1)
			a.pipeDropPerms(i)
		}})
	}
	items = append(items, menuItem{}, menuItem{label: "Done", run: func() {}})
	a.pipeDrop(fmt.Sprintf("set%d", setPerm), items)
	a.menu.sel = sel
}

// setAgents gives step i n agents, adding copies of its last one or taking its last ones away.
func (a *app) setAgents(i, n int) {
	p := a.pipe
	st := p.stages[i]
	was := p.ag
	for len(st.agents) < n {
		a.addAgent(i, len(st.agents)-1)
	}
	for len(st.agents) > n {
		a.removeAgent(i, len(st.agents)-1)
	}
	p.sel, p.ag = i, min(was, len(st.agents)-1)
}

// extraRow is a line of the Skills panel: a skill or plugin the agent uses, or a button to add one.
type extraRow struct {
	label  string
	plugin bool
	add    bool
	name   string
}

// extraRows are the Skills panel's lines that can be picked: only what the agent uses, and while
// setting up, a button to add each kind.
func (p *pipeline) extraRows() []extraRow {
	ag := p.cur()
	var rows []extraRow
	for _, s := range ag.skills {
		rows = append(rows, extraRow{label: either(ag.tool() == "Claude Code", "/", "") + s, name: s})
	}
	if p.state == pipeSetup {
		rows = append(rows, extraRow{label: "+ Add skill", add: true})
	}
	for _, s := range ag.plugins {
		rows = append(rows, extraRow{label: s, plugin: true, name: s})
	}
	if p.state == pipeSetup && ag.tool() != "Codex" {
		rows = append(rows, extraRow{label: "+ Add plugin", plugin: true, add: true})
	}
	return rows
}

func (a *app) pipeSkillsKey(name string) {
	p := a.pipe
	rows := p.extraRows()
	if len(rows) == 0 {
		return
	}
	p.skillRow = min(p.skillRow, len(rows)-1)
	switch name {
	case "up", "down":
		p.skillRow = (p.skillRow + pick(name == "up", len(rows)-1, 1)) % len(rows)
	case " ", "space", "enter":
		a.pipeExtra(rows[p.skillRow], p.skillRow)
	case "delete", "backspace":
		if !rows[p.skillRow].add {
			a.pipeExtra(rows[p.skillRow], p.skillRow)
		}
	}
}

// pipeExtra acts on a line of the Skills panel: a button opens the menu of what's installed for the
// agent's tool and not used yet, and a skill or plugin is taken away.
func (a *app) pipeExtra(row extraRow, at int) {
	p := a.pipe
	ag := p.cur()
	list := pick(row.plugin, &ag.plugins, &ag.skills)
	p.focus, p.skillRow, a.tabFocused = pfSkills, at, true
	if !row.add {
		*list = slices.DeleteFunc(*list, func(s string) bool { return s == row.name })
		p.skillRow = max(0, min(p.skillRow, len(p.extraRows())-1))
		return
	}
	skills, plugins := p.extrasFor(ag.tool())
	have := pick(row.plugin, plugins, skills)
	var items []menuItem
	for _, name := range have {
		if !slices.Contains(*list, name) {
			items = append(items, menuItem{label: either(!row.plugin && ag.tool() == "Claude Code", "/", "") + name, run: func() { *list = append(*list, name) }})
		}
	}
	if len(items) == 0 {
		what := either(row.plugin, "plugins", "skills")
		label := either(len(have) > 0, "It uses all the "+what+" "+ag.tool()+" has", "No "+what+" installed for "+ag.tool())
		items = append(items, menuItem{label: label, run: func() {}})
	}
	a.pipeDrop(either(row.plugin, "plugin", "skill"), items)
}

// pipeChatKey is a key while talking to the selected agent: a number answers what it asks, and
// anything typed is a message, or an answer of your own to its question.
func (a *app) pipeChatKey(ev *tcell.EventKey, name string) {
	p := a.pipe
	e := p.cur().e
	if e == nil || e.chat == nil {
		a.message = "That agent isn't running."
		p.focus = pfFlow
		return
	}
	it := e.chat.pendingApproval()
	typed := strings.TrimSpace(p.say.String())
	switch {
	case name == "pgup" || name == "pgdn":
		p.scroll = max(0, p.scroll+pick(name == "pgup", 10, -10))
	case it != nil && it.questions == nil && typed == "" && strings.Contains("yan123", name) && len(name) == 1:
		allow, always := name == "y" || name == "1" || name == "a" || name == "2", name == "a" || name == "2"
		a.answerTool(e, it, allow, always)
	case it != nil && it.questions != nil && typed == "" && len(name) == 1 && name[0] >= '1' && name[0] <= '9':
		a.askKey(e, it, name)
	case name == "enter":
		switch {
		case typed == "" && it != nil && it.questions != nil:
			a.askKey(e, it, "enter") // Goes on from ticked options.
		case typed == "":
		case it != nil && it.questions != nil:
			a.answerOther(e, it, typed)
			p.say = newField("")
		case it != nil:
			a.message = "It's waiting for an answer first: y allows, a always, n denies."
		default:
			a.sendChat(e.chat, typed)
			p.say = newField("")
			p.scroll = 0
		}
	case name == "up" || name == "down":
	default:
		p.say.edit(ev)
	}
}

// Drawing.

// hint says what the pipeline is doing, and what the keys do now.
func (p *pipeline) hint() (string, string) {
	keys := ""
	switch p.focus {
	case pfSettings:
		keys = "↑↓ choose a setting   ←→ change it   Tab next panel   Esc back to the steps"
	case pfSkills:
		keys = "↑↓ move   Space use it or not   Tab next panel   Esc back to the steps"
	case pfText, pfTask:
		keys = "Type here   Enter new line   Tab next panel   Esc back to the steps"
		if p.focus == pfText && p.hasTask() {
			keys = "Type here   Enter new line   Ctrl+T step or agent constraints   Tab next panel   Esc back"
		}
	case pfChat:
		keys = "Type to message it or answer it   Enter sends   PgUp/PgDn scroll   Esc back to the steps"
	}
	switch p.state {
	case pipeSetup:
		return "Setting up", either(keys != "", keys, "←→ step   ↑↓ agent   +/- agents   m model   e effort   Enter write   Tab panels   r run")
	case pipeRunning:
		if i, k := p.asking(); i >= 0 && keys == "" {
			return "Working: " + p.name(p.run), "y allow  a always  n deny (" + p.agentName(i, k) + ")   Tab answer in its chat   x stop"
		}
		if p.pausing {
			return "Pausing after " + p.name(p.run), either(keys != "", keys, "p pause now   ←→↑↓ agent   Tab talk to it   x stop")
		}
		return "Working: " + p.name(p.run), either(keys != "", keys, "←→↑↓ agent   Tab talk to it   p pause   Enter opens its thread   x stop")
	case pipeDeciding:
		if p.review != nil && keys == "" {
			return "Waiting for you: " + p.name(p.review.step), "Read it above, then choose   ↑↓ PgUp PgDn scroll   Esc later   Tab talk to an agent"
		}
		return "Waiting for you", either(keys != "", keys, "d review the decision   p pause   Tab talk to an agent   Enter opens its thread   x stop")
	case pipeDone:
		return "Done", either(keys != "", keys, "Enter on Report opens it   n same steps again")
	case pipePaused:
		where := "Paused before " + p.name(min(p.resume.Step, len(p.stages)-1))
		switch {
		case p.resume.Decide:
			where = "Paused at a decision after " + p.name(p.resume.Step)
		case p.resume.Cont:
			where = "Paused in " + p.name(p.resume.Step)
		}
		return where, either(keys != "", keys, "p resume   Tab talk to an agent   Enter opens its thread   x stop for good")
	}
	return "Stopped", either(keys != "", keys, "Enter opens an agent's thread   n same steps again")
}

// asking is the agent waiting for the user to answer an approval or a question: the selected one if
// it is, else the first. -1, -1 when none is.
func (p *pipeline) asking() (int, int) {
	waits := func(ag *pipeAgent) bool { return ag.e != nil && ag.e.chat != nil && ag.e.chat.pendingApproval() != nil }
	if waits(p.cur()) {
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

// The colours of the states, the same for an agent, a step, the wires and the header.
func (a *app) pipeWorking() tcell.Style  { return a.th.icon["blue"].Bold(true) }
func (a *app) pipeNeedsYou() tcell.Style { return a.th.icon["yellow"].Bold(true) }

// spinner turns once a second, which is how often the screen is drawn while nothing else happens.
func spinner() string { return string([]rune("◐◓◑◒")[time.Now().Second()%4]) }

// pipeStatus is the pipeline in a line, for its header and the sidebar: an agent waiting on the user
// first, then what it's doing.
func (a *app) pipeStatus() (string, tcell.Style) {
	p := a.pipe
	if i, k := p.asking(); i >= 0 {
		return "● Needs you: " + p.agentName(i, k), a.pipeNeedsYou()
	}
	status, _ := p.hint()
	switch p.state {
	case pipeDeciding:
		return "● " + status, a.pipeNeedsYou()
	case pipeRunning:
		if p.pausing {
			return "⏸ " + status, a.pipeNeedsYou()
		}
		return spinner() + " " + status, a.pipeWorking()
	case pipePaused:
		return "⏸ " + status, a.pipeNeedsYou()
	case pipeDone:
		return "✓ " + status, a.th.success
	case pipeStopped:
		return "■ " + status, a.th.err
	}
	return status, a.th.muted
}

// modelName and effortName are how an agent's settings read.
func (ag *pipeAgent) modelName() string  { return either(ag.model == "", "default", ag.model) }
func (ag *pipeAgent) effortName() string { return either(ag.effort == "", "default", ag.effort) }

// agentState is how an agent box reads once the pipeline runs: its mark, a word, and their colour.
// A step after the one working waits, even if it ran before: it runs again.
func (a *app) agentState(stage, k int) (string, string, tcell.Style) {
	p := a.pipe
	ag := p.stages[stage].agents[k]
	e := ag.e
	switch {
	case e == nil, stage > p.run && p.state != pipeStopped:
		return "○", "waiting", a.th.muted
	case stage > p.run:
		return "○", "didn't run", a.th.muted
	case p.state == pipePaused && p.halted[e]:
		return "⏸", "paused", a.pipeNeedsYou()
	case e.chat == nil && p.state != pipePaused: // Paused, its thread may be asleep: its answer was kept.
		return "■", "stopped", a.th.err
	case e.chat != nil && e.chat.pendingApproval() != nil:
		return "●", "needs you", a.pipeNeedsYou()
	case e.chat != nil && (p.busy[e] || e.chat.busy):
		return spinner(), "working", a.pipeWorking()
	case p.stages[stage].kind == stTest && passed(ag.reply()):
		return "✓", "pass", a.th.success
	case p.stages[stage].kind == stTest:
		return "✗", "fail", a.th.err
	}
	return "✓", "done", a.th.success
}

// stepState is how a whole step reads: an agent that needs the user first, then the step's place in
// the run.
func (a *app) stepState(i int) (string, string, tcell.Style) {
	p := a.pipe
	st := p.stages[i]
	failed := false
	for k := range st.agents {
		icon, word, style := a.agentState(i, k)
		if word == "needs you" {
			return icon, word, style
		}
		failed = failed || word == "fail"
	}
	switch {
	case p.state == pipeSetup:
		return "", "", a.th.muted
	case i > p.run || st.agents[0].e == nil:
		return "○", either(p.state == pipeStopped, "didn't run", "waiting"), a.th.muted
	case i == p.run && p.state == pipeRunning:
		return spinner(), "working", a.pipeWorking()
	case i == p.run && p.state == pipeDeciding:
		return "●", "your call", a.pipeNeedsYou()
	case i == p.run && p.state == pipeStopped:
		return "■", "stopped", a.th.err
	case i == p.run && p.state == pipePaused && p.resume != nil && (p.resume.Cont || p.resume.Decide):
		return "⏸", "paused", a.pipeNeedsYou()
	case failed:
		return "✗", "failed", a.th.err
	}
	return "✓", "done", a.th.success
}

// drawPipe draws the pipeline in the main area: the header, the flow, and the panels under it.
func (a *app) drawPipe(r rect) {
	p := a.pipe
	maxX := r.x + r.w
	setup := p.state == pipeSetup
	var buttons []headerButton
	if setup && len(p.stages) < maxStages {
		buttons = append(buttons, headerButton{" + New step ", " + ", a.th.accent, func() {
			a.pipeSelect(p.sel, p.ag)
			a.addStage()
		}})
	}
	switch {
	case p.state == pipePaused:
		buttons = append(buttons, headerButton{" ▶ Resume ", " ▶ ", a.th.success.Bold(true), func() { a.tabFocused = true; a.resumePipeline() }})
	case p.state == pipeRunning && p.pausing:
		buttons = append(buttons, headerButton{" ⏸ Pause now ", " ⏸ ", a.pipeNeedsYou(), func() { a.tabFocused = true; a.pausePipeline(true) }})
	case p.state == pipeRunning || p.state == pipeDeciding:
		buttons = append(buttons, headerButton{" ⏸ Pause ", " ⏸ ", a.pipeNeedsYou(), func() { a.tabFocused = true; a.pausePipeline(p.state == pipeDeciding) }})
	}
	buttons = append(buttons,
		headerButton{" + New pipeline ", " ⛓ ", a.th.accent, a.newPipelineAsk},
		headerButton{" × Close ", " × ", a.th.muted, a.closePipeline})
	bx := a.headerButtons(r.y, r.x+1, maxX-1, buttons) // The buttons come first, then the name and status in what's left.
	status, style := a.pipeStatus()
	room := max(0, bx-1-(r.x+1)-runewidth.StringWidth(status)-2)
	x := a.put(r.x+1, r.y, bx-1, runewidth.Truncate("⛓ "+p.title(), max(12, room), "…"), a.th.primary.Bold(true))
	a.put(x+2, r.y, bx-1, status, style)
	a.fillBorder(rect{r.x, r.y + 1, r.w, 1}, a.th.border)

	// The flow takes what it needs, and the panels the rest, from a third of the height to a half.
	most := 1
	for _, st := range p.stages {
		most = max(most, len(st.agents))
	}
	flowH := 3 + most*4 + 1
	panelH := max(min(setRows+3, r.h/3), min(r.h/2, r.h-2-flowH-1))
	panelY := r.y + r.h - panelH
	flow := rect{r.x, r.y + 2, r.w, panelY - 1 - (r.y + 2)}
	a.pipeFlow(flow)
	if p.review != nil && p.state == pipeDeciding {
		a.drawPipeReview(flow)
	}

	_, keys := p.hint()
	keyStyle := a.th.muted
	if _, k := p.asking(); k >= 0 && p.state == pipeRunning {
		keyStyle = a.pipeNeedsYou()
	}
	if p.state == pipeDeciding && len(a.prompts) > 0 { // The question waiting, which the status line also asks.
		keys, keyStyle = "▶ "+a.prompts[0].text, a.pipeNeedsYou()
		for _, c := range a.prompts[0].choices {
			keys += fmt.Sprintf("  [%c] %s", c.key, c.label)
		}
	}
	a.put(r.x+1, panelY-1, maxX, keys, keyStyle)
	a.pipePanels(rect{r.x + 1, panelY, r.w - 2, panelH})
}

// pipeFlow draws the steps left to right, each a column of agent boxes, joined by wires. A box is
// filled with its agent's state's colour once the pipeline runs.
func (a *app) pipeFlow(r rect) {
	p := a.pipe
	maxX := r.x + r.w
	setup := p.state == pipeSetup
	n := len(p.stages)
	gap := pick(r.w >= 100, 5, 3)
	colW := max(16, min(24, (r.w-2-(n-1)*gap)/n))
	vis := max(1, min(n, (r.w-2+gap)/(colW+gap)))
	p.left = max(0, min(p.left, p.sel, n-vis))
	if p.sel >= p.left+vis {
		p.left = p.sel - vis + 1
	}
	if p.left > 0 {
		a.put(r.x, r.y+1, maxX, "◀", a.th.accent)
	}
	if p.left+vis < n {
		a.put(maxX-1, r.y+1, maxX, "▶", a.th.accent)
	}
	const boxH = 3
	top := r.y + 3 // Under the agents line and the steps' names.
	avail := max(boxH, r.y+r.h-top)
	most := 1
	for _, st := range p.stages[p.left : p.left+vis] {
		most = max(most, len(st.agents))
	}
	rowH := pick(most*(boxH+1) <= avail, boxH+1, boxH)
	fit := max(1, avail/rowH)
	p.fit = max(1, (avail-2)/rowH) // Boxes a scrolled column shows, between its two markers.
	lines := func(n int) int { return pick(n <= fit, n*rowH, p.fit*rowH+2) }
	tallest := 0
	for _, st := range p.stages[p.left : p.left+vis] {
		tallest = max(tallest, lines(len(st.agents)))
	}
	var prev []int
	for i := p.left; i < p.left+vis; i++ {
		st := p.stages[i]
		cx := r.x + 1 + (i-p.left)*(colW+gap)
		a.pipeStepHead(i, cx, r.y, colW)

		n := len(st.agents)
		y := top + (tallest-lines(n))/2
		from, to := 0, n
		if n > fit {
			if i == p.sel {
				p.showAgent()
			}
			st.top = max(0, min(st.top, n-p.fit))
			from, to = st.top, st.top+p.fit
			a.pipeMore(i, cx, y, colW, 0, from, -1)
			y++
		}
		var mids []int
		for k := from; k < to; k++ {
			a.pipeAgentBox(i, k, st.agents[k], cx, y, colW)
			mids = append(mids, y+1)
			y += rowH
		}
		if n > fit {
			a.pipeMore(i, cx, y-rowH+boxH, colW, to, n, 1)
		}
		if i > p.left {
			wire := a.th.border
			if !setup && i <= p.run && st.agents[0].e != nil { // Reached: done, or flowing into the step working.
				wire = pick(i == p.run && p.state == pipeRunning, a.pipeWorking().Bold(false), a.th.success)
			}
			a.pipeWires(cx-gap, gap, prev, mids, wire)
		}
		prev = mids
	}
}

// pipeMore draws, over or under a column that scrolls, how many of its agents are hidden that way,
// agents from to to, and their states summed up. A click scrolls a page that way.
func (a *app) pipeMore(i, x, y, w, from, to, dir int) {
	if from >= to {
		return
	}
	text := fmt.Sprintf("%s %d more", either(dir < 0, "▲", "▼"), to-from)
	if a.pipe.state != pipeSetup {
		counts := map[string]int{}
		var order []string
		for k := from; k < to; k++ {
			icon, _, _ := a.agentState(i, k)
			if counts[icon] == 0 {
				order = append(order, icon)
			}
			counts[icon]++
		}
		text += " "
		for _, icon := range order {
			text += fmt.Sprintf(" %s%d", icon, counts[icon])
		}
	}
	a.put(x+1, y, x+w, runewidth.Truncate(text, w-1, "…"), a.th.accent)
	a.hits = append(a.hits, hit{area: rect{x, y, w, 1}, click: func(int, int, tcell.ModMask) { a.pipeScroll(i, dir*a.pipe.fit) },
		wheel: func(d int) { a.pipeScroll(i, d) }})
}

// pipeScroll moves step i's column by delta agents.
func (a *app) pipeScroll(i, delta int) {
	p := a.pipe
	st := p.stages[i]
	st.top = max(0, min(st.top+delta, len(st.agents)-p.fit))
	if i == p.sel && (p.ag < st.top || p.ag >= st.top+p.fit) { // The selection goes with what's shown.
		p.ag = max(st.top, min(p.ag, st.top+p.fit-1))
	}
}

// showAgent scrolls the selected step's column to its selected agent.
func (p *pipeline) showAgent() {
	st := p.stages[p.sel]
	if p.ag < st.top {
		st.top = p.ag
	}
	if p.ag >= st.top+p.fit {
		st.top = p.ag - p.fit + 1
	}
}

// pipeStepHead draws, over a step, how many agents it has (with − and + on the selected one), or its
// state once it runs, then its name, with a × to remove it while setting up.
func (a *app) pipeStepHead(i, x, y, w int) {
	p := a.pipe
	st := p.stages[i]
	setup := p.state == pipeSetup
	n := len(st.agents)
	selected := i == p.sel
	icon, word, style := a.stepState(i)
	switch {
	case !setup: // Its state, then how many agents share it.
		at := a.put(x, y, x+w, icon+" "+word, style)
		if n > 1 {
			a.put(at, y, x+w, fmt.Sprintf("  ×%d", n), a.th.accent)
		}
	case selected && st.kind != stPlan && st.kind != stReport:
		at := a.put(x, y, x+w, "Agents ", a.th.accent.Bold(true))
		minus := at
		at = a.put(at, y, x+w, "[−]", a.th.accent)
		at = a.put(at, y, x+w, fmt.Sprintf(" %d ", n), a.th.primary.Bold(true))
		plus := at
		a.put(at, y, x+w, "[+]", a.th.accent)
		a.hits = append(a.hits,
			hit{area: rect{minus, y, 3, 1}, click: func(int, int, tcell.ModMask) { a.pipeSelect(i, n-1); a.removeAgent(i, n-1) }},
			hit{area: rect{plus, y, 3, 1}, click: func(int, int, tcell.ModMask) { a.pipeSelect(i, n-1); a.addAgent(i, n-1) }})
	case n > 1:
		a.put(x, y, x+w, fmt.Sprintf("%d agents", n), a.th.accent)
	}

	nameStyle := pick(selected, a.th.accent.Bold(true), a.th.primary)
	end := x + w
	if setup && p.removable(i) == "" {
		end -= 2
		a.put(end+1, y+1, x+w, "×", a.th.err)
		a.hits = append(a.hits, hit{area: rect{end, y + 1, 2, 1}, click: func(int, int, tcell.ModMask) {
			a.pipeSelect(i, 0)
			a.removeStage(i)
		}})
	}
	a.put(x, y+1, end, runewidth.Truncate(stageKinds[st.kind].icon+" "+p.name(i), max(0, end-x), "…"), nameStyle)
	a.hits = append(a.hits, hit{area: rect{x, y + 1, max(0, end-x), 1}, click: func(int, int, tcell.ModMask) { a.pipeSelect(i, 0) }})
}

// pipeAgentBox draws one agent: a box with what it does while setting up, or filled with its state's
// colour once it runs. The selected one is marked and bold.
func (a *app) pipeAgentBox(i, k int, ag *pipeAgent, x, y, w int) {
	p := a.pipe
	st := p.stages[i]
	selected := i == p.sel && k == p.ag
	title := p.name(i)
	if len(st.agents) > 1 {
		title = fmt.Sprintf("Agent %d of %d", k+1, len(st.agents))
	}
	var text string
	var fill tcell.Color
	border := pick(selected, a.th.borderFocus, a.th.border)
	textStyle := a.th.muted
	if p.state == pipeSetup {
		switch {
		case st.kind == stPlan:
			text = "gives the tasks"
		case st.kind == stReport:
			text = "writes the report"
		case ag.task != "": // Kept from a pipeline set up before Plan gave the tasks.
			text, textStyle = strings.ReplaceAll(strings.TrimSpace(ag.task), "\n", " "), a.th.primary
		default:
			text = "task from the plan"
		}
		if selected {
			_, fill, _ = a.th.active.Decompose()
		}
	} else {
		icon, word, s := a.agentState(i, k)
		text, textStyle = icon+" "+word, s
		if word != "waiting" && word != "didn't run" {
			fill = fgOf(s)
		} else if part := firstLine(p.planFor(i, k)); part != "" && st.kind != stPlan && st.kind != stReport {
			text = icon + " " + part // What the plan gave it, until it starts.
		}
	}
	if selected {
		text = "▸ " + text
	}
	if fill != tcell.ColorDefault && !a.lowColour() {
		ink := tcell.NewRGBColor(0x11, 0x11, 0x1b) // Dark text reads on every state's colour, in every theme.
		if p.state == pipeSetup {
			ink = a.th.fg // On the selection's colour, as everywhere else.
		}
		on := tcell.StyleDefault.Background(fill).Foreground(ink)
		border, textStyle = on.Bold(selected), on.Bold(true)
	}
	edge := strings.Repeat("─", w-2)
	a.put(x, y, x+w, "╭"+edge+"╮", border)
	a.put(x+2, y, x+w-1, runewidth.Truncate(" "+title+" ", w-4, "…"), border)
	a.put(x, y+1, x+w, "│"+strings.Repeat(" ", w-2)+"│", border)
	a.put(x+2, y+1, x+w-1, runewidth.Truncate(text, w-3, "…"), textStyle)
	a.put(x, y+2, x+w, "╰"+edge+"╯", border)
	a.hits = append(a.hits, hit{area: rect{x, y, w, 3}, click: func(int, int, tcell.ModMask) { a.pipeSelect(i, k) },
		wheel: func(d int) { a.pipeScroll(i, d) }})
}

// pipePanels draws the three panels under the flow: Settings, Skills, and the text to write or the
// agent's chat.
func (a *app) pipePanels(r rect) {
	w1, w2 := 32, 28
	if r.w < 100 {
		w1, w2 = 24, 22
	}
	w3 := r.w - w1 - w2 - 2
	a.pipeSettingsPanel(rect{r.x, r.y, w1, r.h})
	a.pipeSkillsPanel(rect{r.x + w1 + 1, r.y, w2, r.h})
	text := rect{r.x + w1 + w2 + 2, r.y, w3, r.h}
	if a.pipe.state == pipeSetup {
		a.pipeTextPanel(text)
	} else {
		a.pipeChatPanel(text)
	}
}

// panel draws a panel's box and title, its border bright when it has the keys, and makes a click on
// it give it the keys. It returns the inside.
func (a *app) panel(r rect, title string, focused bool, focus func()) rect {
	style := pick(focused, a.th.borderFocus, a.th.border)
	edge := strings.Repeat("─", max(0, r.w-2))
	a.put(r.x, r.y, r.x+r.w, "╭"+edge+"╮", style)
	a.put(r.x+2, r.y, r.x+r.w-1, runewidth.Truncate(" "+title+" ", max(0, r.w-4), "…"), pick(focused, a.th.accent.Bold(true), a.th.primary.Bold(true)))
	for y := r.y + 1; y < r.y+r.h-1; y++ {
		a.put(r.x, y, r.x+1, "│", style)
		a.put(r.x+r.w-1, y, r.x+r.w, "│", style)
	}
	a.put(r.x, r.y+r.h-1, r.x+r.w, "╰"+edge+"╯", style)
	if focus != nil {
		a.hits = append(a.hits, hit{area: r, click: func(int, int, tcell.ModMask) { focus() }})
	}
	return rect{r.x + 1, r.y + 1, r.w - 2, r.h - 2}
}

func (a *app) pipeSettingsPanel(r rect) {
	p := a.pipe
	setup := p.state == pipeSetup
	focused := a.tabFocused && p.focus == pfSettings
	var in rect
	if setup {
		in = a.panel(r, "Settings", focused, func() { a.pipeFocus(pfSettings) })
	} else {
		in = a.panel(r, "Settings", false, nil)
	}
	ag := p.cur()
	st := p.stages[p.sel]
	tool := ag.tool()
	effort := ag.effortName()
	if tool == "OpenCode" && ag.model == "" {
		effort = "pick a model first"
	}
	rows := []struct{ label, value string }{
		{"Provider", tool + either(a.toolInstalled(tool), "", " (missing)")},
		{"Model", a.modelLabel(tool, ag.model)},
		{"Effort", effort},
		{"Agents", fmt.Sprint(len(st.agents))},
		{"Review", reviewLabel(st)},
		{"Permission", permLabel(p.perm)},
		{"Usage", limitLabel(p.limit)},
		{"Context", contextLabel(p.full)},
	}
	maxX := in.x + in.w
	who := p.name(p.sel) + either(len(st.agents) > 1, fmt.Sprintf(" · agent %d", p.ag+1), "")
	a.put(in.x+1, in.y, maxX, runewidth.Truncate(who, in.w-1, "…"), a.th.muted)
	for i, row := range rows {
		y := in.y + 1 + i
		if y >= in.y+in.h {
			return
		}
		vx := in.x + 12
		p.spots[fmt.Sprintf("set%d", i)] = rect{vx - 1, y, in.w - 11, 1}
		style, valueStyle := a.th.primary, a.th.icon["cyan"]
		if focused && i == p.setRow {
			style, valueStyle = a.th.active, a.th.active
			a.put(in.x, y, maxX, strings.Repeat(" ", in.w), a.th.active)
		}
		if i == setProvider && !a.toolInstalled(tool) {
			valueStyle = pick(focused && i == p.setRow, valueStyle, a.th.err)
		}
		a.put(in.x+1, y, maxX, row.label, style)
		fixed := !setup && !(i == setLimit && p.state == pipePaused) || (i == setAgents || i == setReview) && !p.hasTask() || (i == setEffort && tool == "OpenCode" && ag.model == "")
		if fixed {
			a.put(vx, y, maxX, runewidth.Truncate(row.value, max(0, maxX-vx), "…"), pick(focused && i == p.setRow, valueStyle, a.th.muted))
			continue
		}
		a.put(vx, y, maxX, runewidth.Truncate(row.value, max(0, maxX-vx-2), "…")+" ▾", valueStyle)
		row := i
		a.hits = append(a.hits, hit{area: rect{in.x, y, in.w, 1}, click: func(int, int, tcell.ModMask) { a.pipeDropSetting(row) }})
	}
}

// pipeSkillsPanel lists only the skills and plugins the agent uses. While setting up, + Add skill and
// + Add plugin open a menu of what's installed for its tool, and × takes one away.
func (a *app) pipeSkillsPanel(r rect) {
	p := a.pipe
	setup := p.state == pipeSetup
	focused := a.tabFocused && p.focus == pfSkills
	var in rect
	if setup {
		in = a.panel(r, "Skills and plugins", focused, func() { a.pipeFocus(pfSkills) })
	} else {
		in = a.panel(r, "Skills and plugins", false, nil)
	}
	ag := p.cur()
	rows := p.extraRows()
	type line struct {
		text string
		row  int // Into rows, or -1 for a heading or a note.
	}
	lines := []line{{"Skills", -1}}
	if !setup && len(ag.skills) == 0 {
		lines = append(lines, line{"none", -1})
	}
	for i, row := range rows {
		if row.plugin && (i == 0 || !rows[i-1].plugin) {
			lines = append(lines, line{"Plugins", -1})
		}
		lines = append(lines, line{row.label, i})
	}
	if ag.tool() == "Codex" {
		lines = append(lines, line{"Plugins", -1}, line{"Codex has none", -1})
	} else if !setup && len(ag.plugins) == 0 {
		lines = append(lines, line{"Plugins", -1}, line{"none", -1})
	}
	first := 0
	for j, l := range lines {
		if l.row == p.skillRow && j >= in.h {
			first = j - in.h + 1
		}
	}
	maxX := in.x + in.w
	for j := first; j < len(lines) && j-first < in.h; j++ {
		l := lines[j]
		y := in.y + j - first
		if l.row < 0 {
			heading := l.text == "Skills" || l.text == "Plugins"
			a.put(in.x+pick(heading, 1, 2), y, maxX, l.text, pick(heading, a.th.icon["cyan"].Bold(true), a.th.muted))
			continue
		}
		row := rows[l.row]
		if row.add {
			p.spots[either(row.plugin, "plugin", "skill")] = rect{in.x + 2, y, in.w - 2, 1}
		}
		style := pick(row.add, a.th.accent, a.th.primary)
		if focused && l.row == p.skillRow {
			style = a.th.active
			a.put(in.x, y, maxX, strings.Repeat(" ", in.w), a.th.active)
		}
		a.put(in.x+2, y, maxX-2, runewidth.Truncate(either(row.add, "", "• ")+row.label, max(0, in.w-4), "…"), style)
		if !setup {
			continue
		}
		at := l.row
		if !row.add {
			a.put(maxX-2, y, maxX, "×", a.th.err)
		}
		a.hits = append(a.hits, hit{area: rect{in.x, y, in.w, 1}, click: func(int, int, tcell.ModMask) { a.pipeExtra(row, at) }})
	}
}

// pipeTextPanel is where the pipeline's words are written while it's set up: Plan's prompt, or a
// step's constraints, or the selected agent's.
func (a *app) pipeTextPanel(r rect) {
	p := a.pipe
	st := p.stages[p.sel]
	textFocused := a.tabFocused && p.focus == pfText
	taskFocused := false
	title := "Prompt"
	if p.hasTask() {
		title = either(p.own, "Agent constraints · "+p.agentName(p.sel, p.ag), "Step constraints · "+p.name(p.sel))
	}
	in := a.panel(r, title, textFocused || taskFocused, nil)
	fieldOf := func(focused bool, text string) *textField {
		if focused {
			return p.field
		}
		return newField(text)
	}
	top, textH := in.y, in.h
	if p.hasTask() && in.h >= 2 {
		// Which constraints are written: the step's, or the selected agent's. Each keeps its own text,
		// and an agent follows both.
		x, maxX := in.x+1, in.x+in.w
		for _, o := range []struct {
			own   bool
			label string
		}{{false, "Step constraints"}, {true, "Agent constraints (" + p.agentName(p.sel, p.ag) + ")"}} {
			on := p.own == o.own
			has := strings.TrimSpace(either(o.own, p.cur().rules, st.rules)) != ""
			label := either(on, "● ", "○ ") + o.label + either(has && !on, " ✓", "")
			start := x
			x = a.put(x, top, maxX, label, pick(on, a.th.accent.Bold(true), a.th.primary))
			own := o.own
			a.hits = append(a.hits, hit{area: rect{start, top, x - start, 1}, click: func(int, int, tcell.ModMask) { a.ownRules(own) }})
			x = a.put(x, top, maxX, "   ", a.th.muted)
		}
		top, textH = top+1, in.h-1
	}
	placeholder := "What should the agents build or change? Plan gives each agent its task from it."
	if p.hasTask() {
		placeholder = either(p.own, "Optional. This agent's own rules, on top of the step's, like \"only touch the API\".",
			"Optional. The step's rules, like \"use Node 20\" or \"don't change the API\".")
	}
	if st.kind == stPlan && textH >= 6 {
		textH = in.h / 2
	}
	defer func() {
		if st.kind != stPlan || textH == in.h {
			return
		}
		// What Plan will be told of the pipeline, so its shape can be checked before it runs.
		y := in.y + textH
		a.put(in.x+1, y, in.x+in.w, runewidth.Truncate("The planner is told this pipeline, and writes each agent's part:", in.w-2, "…"), a.th.primary.Bold(true))
		for _, line := range strings.Split(strings.TrimRight(a.pipeStructure(), "\n"), "\n") {
			if y++; y >= in.y+in.h {
				break
			}
			a.put(in.x+1, y, in.x+in.w, runewidth.Truncate(line, in.w-2, "…"), a.th.muted)
		}
	}()
	a.drawField(fieldOf(textFocused, *p.written()), rect{in.x + 1, top, in.w - 2, textH}, textFocused, placeholder, func() {
		if !textFocused {
			a.pipeFocus(pfText)
		}
	})
}

// pipeChatPanel shows the selected agent's chat while the pipeline runs: what it says, what it runs,
// and what it asks, with a line under it to answer or message it.
func (a *app) pipeChatPanel(r rect) {
	p := a.pipe
	focused := a.tabFocused && p.focus == pfChat
	ag := p.cur()
	name := p.agentName(p.sel, p.ag)
	model, effort := ag.model, ag.effort
	if ag.e != nil && ag.e.chat != nil { // What it's working with now: /model or /effort may have changed it.
		model, effort = ag.e.chat.model, ag.e.chat.effort
	}
	what := a.modelLabel(ag.tool(), model) + either(model == "", " model", "") + " · " + either(effort == "", "default", effort) + " effort"
	in := a.panel(r, "Answers / Questions / chat · "+name+" · "+what, focused, func() { a.pipeFocus(pfChat) })
	if in.h < 2 || in.w < 8 {
		return
	}
	maxX := in.x + in.w
	area := rect{in.x, in.y, in.w, in.h - 1}
	switch {
	case ag.e == nil:
		a.put(in.x+1, in.y, maxX, "It hasn't started yet.", a.th.muted)
		return
	case ag.e.chat == nil:
		text := either(ag.last == "", "It isn't running. Enter on its box opens its thread.", "Its last answer:\n\n"+ag.last)
		var lines []string
		for _, para := range strings.Split(text, "\n") {
			lines = append(lines, wrapText(para, max(1, in.w-2))...)
		}
		p.scroll = max(0, min(p.scroll, len(lines)-in.h))
		for j := 0; j < in.h && p.scroll+j < len(lines); j++ {
			a.put(in.x+1, in.y+j, maxX, lines[p.scroll+j], pick(j == 0 && ag.last != "", a.th.muted, a.th.primary))
		}
		return
	}
	c := ag.e.chat
	lines := a.chatLines(ag.e, c, "Claude Code", max(1, area.w-chatGutter-1))
	p.scroll = max(0, min(p.scroll, len(lines)-area.h))
	a.drawChatLines(lines, area, max(0, len(lines)-area.h-p.scroll))

	// The line to answer or message it.
	y := in.y + in.h - 1
	it := c.pendingApproval()
	hint := "Message this agent · Enter sends"
	switch {
	case it != nil && it.questions != nil:
		hint = "A number picks · or type your own answer · Enter sends"
	case it != nil:
		hint = "y allow · a always · n deny"
	}
	at := a.put(in.x+1, y, maxX, "❯ ", pick(focused, a.th.accent, a.th.muted))
	text := []rune(p.say.String())
	for runewidth.StringWidth(string(text)) > maxX-at-1 && len(text) > 0 {
		text = text[1:]
	}
	end := a.put(at, y, maxX, string(text), a.th.primary)
	if len(text) == 0 {
		a.put(at, y, maxX, hint, a.th.muted)
	}
	if focused && a.overlayFree() {
		a.screen.ShowCursor(min(end, maxX-1), y)
	}
}

// pipeWires joins one step's boxes to the next's through a bus in the gap: from every box on the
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

// firstLine is the first line of text with something on it, without Markdown's list marks.
func firstLine(text string) string {
	for _, line := range strings.Split(text, "\n") {
		if line = strings.TrimLeft(strings.TrimSpace(line), "-*# "); line != "" {
			return line
		}
	}
	return ""
}

// reviewLabel is how a step's Review setting reads.
func reviewLabel(st *pipeStage) string {
	switch {
	case st.kind == stPlan:
		return "always"
	case st.kind == stReport:
		return "—"
	case st.review:
		return "after it"
	}
	return "no"
}
