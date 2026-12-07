package app

import (
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/mattn/go-runewidth"
)

// Orchestrator's sidebar has two tabs. Threads is the tree of threads, with Changes, Todo and History.
// Pipelines is the pipeline: the current one with its steps and agents, the paused ones saved for other
// folders, and the earlier ones. A pipeline's agents are threads, but they stay out of Threads unless
// the user asks for one to be shown there.

const (
	tabThreads = iota
	tabPipelines
)

// listed reports whether the entry is one of the threads: not a shell, not deleted, and not a
// pipeline's agent that the user hasn't asked to see here.
func (e *sessionEntry) listed() bool {
	return !e.isShell && !e.Hidden && (e.Pipeline == "" || e.Shown)
}

// setTab shows a tab, with the selection it last had.
func (a *app) setTab(t int) {
	s := &a.sessions
	if t == s.tab {
		return
	}
	s.tabSel[s.tab], s.tab = s.sel, t
	s.sel = s.tabSel[t]
}

// pickTab shows the tab an entry is in: a pipeline's agent stays in the Pipelines tab unless it's
// shown with the threads and that's where the user is.
func (a *app) pickTab(e *sessionEntry) {
	switch {
	case e.Pipeline == "" || (e.Shown && a.sessions.tab == tabThreads):
		a.setTab(tabThreads)
	default:
		a.setTab(tabPipelines)
		if a.pipe != nil && e.Pipeline == a.pipe.id {
			a.fold("pl:cur", false)
		} else {
			a.fold("ps:"+e.Pipeline, false)
		}
	}
}

// aiRows are the rows of the tab shown.
func (a *app) aiRows() []aiRow {
	if a.sessions.tab == tabPipelines {
		return a.pipelineRows()
	}
	return a.threadRowsAll()
}

// isFolded reports whether a group is folded: the earlier pipelines are, until they're opened.
func (a *app) isFolded(key string) bool {
	if v, ok := a.sessions.folded[key]; ok {
		return v
	}
	return strings.HasPrefix(key, "ps:")
}

// pipeRef says where a row of the current pipeline goes in its flow: step and agent, -1 for none.
type pipeRef struct {
	step, agent int
	status      bool // The pipeline's status line.
}

// pausedPipe is a paused pipeline saved for a folder.
type pausedPipe struct {
	dir, title string
}

// pausedPipes are the paused pipelines saved for folders other than the current pipeline's, read at
// most once a second.
func (a *app) pausedPipes() []pausedPipe {
	s := &a.sessions
	path := a.pipelinesPath()
	if path == "" {
		return nil
	}
	if time.Since(s.pausedAt) > time.Second {
		s.paused, s.pausedAt = nil, time.Now()
		saved := readPipelines(path)
		for _, dir := range slices.Sorted(maps.Keys(saved)) {
			sp := saved[dir]
			if len(sp.Stages) == 0 {
				continue
			}
			first, _, _ := strings.Cut(strings.TrimSpace(sp.Stages[0].Rules), "\n")
			s.paused = append(s.paused, pausedPipe{dir: dir, title: either(first == "", "New pipeline", first)})
		}
	}
	var out []pausedPipe
	for _, p := range s.paused {
		if a.pipe == nil || a.pipe.dir != p.dir {
			out = append(out, p)
		}
	}
	return out
}

// pipeGroups are the earlier pipelines' agents, by run, the newest run first.
func (a *app) pipeGroups() [][]*sessionEntry {
	var ids []string
	by := map[string][]*sessionEntry{}
	for _, e := range a.sessions.entries {
		if e.Pipeline == "" || e.Hidden || (a.pipe != nil && e.Pipeline == a.pipe.id) {
			continue
		}
		if _, ok := by[e.Pipeline]; !ok {
			ids = append(ids, e.Pipeline)
		}
		by[e.Pipeline] = append(by[e.Pipeline], e)
	}
	var out [][]*sessionEntry
	for _, id := range ids {
		list := by[id]
		slices.SortStableFunc(list, func(l, r *sessionEntry) int { return l.Created.Compare(r.Created) })
		out = append(out, list)
	}
	slices.SortStableFunc(out, func(l, r []*sessionEntry) int { return r[len(r)-1].Created.Compare(l[len(l)-1].Created) })
	return out
}

// pipelineRows is the Pipelines tab: the current pipeline, the paused ones, and the earlier ones.
func (a *app) pipelineRows() []aiRow {
	var rows []aiRow
	if p := a.pipe; p != nil {
		rows = append(rows, aiRow{key: "pl:cur", label: p.title(), pipe: &pipeRef{step: -1, agent: -1}})
		if !a.isFolded("pl:cur") {
			rows = append(rows, aiRow{depth: 1, pipe: &pipeRef{step: -1, agent: -1, status: true}})
			for i, st := range p.stages {
				key := "pt:" + strconv.Itoa(i)
				rows = append(rows, aiRow{key: key, label: p.name(i), depth: 1, pipe: &pipeRef{step: i, agent: -1}})
				if a.isFolded(key) {
					continue
				}
				for k, ag := range st.agents {
					rows = append(rows, aiRow{label: p.agentName(i, k), depth: 2, e: ag.e, pipe: &pipeRef{step: i, agent: k}})
				}
			}
		}
	}
	for _, pp := range a.pausedPipes() {
		rows = append(rows, aiRow{key: "pp:" + pp.dir, label: pp.title, paused: &pausedPipe{dir: pp.dir, title: pp.title}})
	}
	if groups := a.pipeGroups(); len(groups) > 0 {
		rows = append(rows, aiRow{key: "pe:", label: fmt.Sprintf("Earlier pipelines (%d)", len(groups))})
		if !a.isFolded("pe:") {
			for _, list := range groups {
				key := "ps:" + list[0].Pipeline
				newest := list[len(list)-1].Created
				rows = append(rows, aiRow{key: key, label: list[0].PipeTitle + "  " + newest.Format("Jan 2, 15:04"), depth: 1})
				if a.isFolded(key) {
					continue
				}
				for _, e := range list {
					rows = append(rows, aiRow{label: e.Name, depth: 2, e: e})
				}
			}
		}
	}
	if e := a.sessions.cur; e != nil && e.Pipeline != "" { // An agent open as a thread: its changes and list.
		rows = append(rows, a.threadRows()...)
	}
	return rows
}

// pipelineCount is what the Pipelines tab counts.
func (a *app) pipelineCount() int {
	n := len(a.pausedPipes()) + len(a.pipeGroups())
	if a.pipe != nil {
		n++
	}
	return n
}

// threadCount is how many threads the Threads tab lists.
func (a *app) threadCount() int {
	n := 0
	for _, e := range a.sessions.entries {
		if e.listed() {
			n++
		}
	}
	return n
}

// pipeNeedsUser reports whether an agent or the pipeline waits on the user, for the tab's marker.
func (a *app) pipeNeedsUser() bool {
	if p := a.pipe; p != nil {
		if i, _ := p.asking(); i >= 0 || p.state == pipeDeciding {
			return true
		}
	}
	for _, e := range a.sessions.entries {
		if e.Pipeline != "" && e.chat != nil && e.chat.pendingApproval() != nil {
			return true
		}
	}
	return false
}

// inRunningPipe reports whether an entry is an agent of the pipeline that's running or waiting on a
// decision: deleting it would break the run.
func (a *app) inRunningPipe(e *sessionEntry) bool {
	p := a.pipe
	return p != nil && (p.state == pipeRunning || p.state == pipeDeciding) && p.has(e)
}

func (p *pipeline) has(e *sessionEntry) bool {
	for _, st := range p.stages {
		for _, ag := range st.agents {
			if ag.e == e {
				return true
			}
		}
	}
	return false
}

// pipeForget lets the pipeline go of an agent's thread that's deleted.
func (a *app) pipeForget(e *sessionEntry) {
	if a.pipe == nil {
		return
	}
	for _, st := range a.pipe.stages {
		for _, ag := range st.agents {
			if ag.e == e {
				ag.e = nil
				delete(a.pipe.busy, e)
				delete(a.pipe.halted, e)
			}
		}
	}
}

// Keys.

// doInPipelines handles the keys that mean something else in the Pipelines tab. It reports whether it did.
func (a *app) doInPipelines(action string, rows []aiRow, row aiRow, ok bool) bool {
	s := &a.sessions
	switch action {
	case "panel.new":
		a.newPipeline()
	case "tree.refresh":
		s.pausedAt = time.Time{}
	case "tree.select":
		switch {
		case !ok:
		case row.change != nil || row.todo != nil:
			return false
		case row.pipe != nil:
			a.openPipeRow(row)
		case row.paused != nil:
			a.openPaused(row.paused.dir)
		case row.e != nil:
			a.openEntry(row.e) // Not shown with the threads for it: it's a thread to read.
		case row.key != "":
			a.fold(row.key, !a.isFolded(row.key))
		}
	case "tree.open":
		if ok && row.key != "" && row.e == nil {
			a.fold(row.key, false)
		}
	case "tree.close":
		if ok && row.key != "" && row.e == nil && !a.isFolded(row.key) {
			a.fold(row.key, true)
			break
		}
		for i := s.sel - 1; ok && i >= 0; i-- { // Up to the group.
			if rows[i].depth < row.depth {
				s.sel = i
				break
			}
		}
	case "session.hide":
		if ok {
			a.deleteInPipelines(row)
		}
	case "session.fork", "session.pin", "session.worktree":
		a.message = "Forking, pinning and worktrees are for threads: t shows this agent in Threads first."
	default:
		return false
	}
	return true
}

// toggleShown shows a pipeline's agent with the threads, or takes it off them.
func (a *app) toggleShown(row aiRow, ok bool) {
	if !ok || row.e == nil || row.e.Pipeline == "" {
		a.message = "t shows a pipeline's agent in Threads: select one in Pipelines."
		return
	}
	e := row.e
	e.Shown = !e.Shown
	a.saveSessions()
	a.message = e.Name + either(e.Shown, " is in Threads now. t takes it back.", " is hidden from Threads.")
}

// openPipeRow goes to a row of the current pipeline, in its flow.
func (a *app) openPipeRow(row aiRow) {
	a.showPipeline()
	p := a.pipe
	if row.pipe.step >= 0 && row.pipe.step < len(p.stages) {
		a.pipeSelect(row.pipe.step, max(0, min(row.pipe.agent, len(p.stages[row.pipe.step].agents)-1)))
	}
}

// newPipeline is ✚ New pipeline: the pipeline's page, asking before a pipeline there is thrown away.
func (a *app) newPipeline() {
	had := a.pipe != nil
	a.showPipeline()
	if had {
		a.newPipelineAsk()
	}
}

// openPaused brings back the pipeline paused for a folder, putting the current one away if that's no loss.
func (a *app) openPaused(dir string) {
	open := func() {
		a.pipe = nil
		a.moveToPath(dir)
		a.showPipeline()
	}
	switch p := a.pipe; {
	case p == nil:
		open()
	case p.state == pipeRunning || p.state == pipeDeciding:
		a.message = "Pause or stop the pipeline that's running first."
	case p.state == pipeSetup && strings.TrimSpace(p.stages[0].rules) != "":
		a.ask("Open the paused pipeline? This one's prompt and settings go.", choice{'y', "Open", open}, choice{'n', "Cancel", func() {}})
	default:
		open()
	}
}

// deleteInPipelines is Del in the Pipelines tab.
func (a *app) deleteInPipelines(row aiRow) {
	switch {
	case row.pipe != nil && row.e != nil:
		if p := a.pipe; p.state == pipeRunning || p.state == pipeDeciding || p.state == pipePaused {
			a.message = "Stop the pipeline (x on its page) before deleting its agents."
			return
		}
		a.hideEntry(row.e)
	case row.pipe != nil:
		a.message = "× Close puts the pipeline away. x on its page stops it."
	case row.paused != nil:
		dir := row.paused.dir
		a.ask("Forget the pipeline paused in "+filepath.Base(dir)+"? Its threads stay.", choice{'y', "Forget", func() {
			all := readPipelines(a.pipelinesPath())
			delete(all, dir)
			a.writePipelines(all)
			a.sessions.pausedAt = time.Time{}
		}}, choice{'n', "Cancel", func() {}})
	case row.e != nil:
		a.hideEntry(row.e)
	case strings.HasPrefix(row.key, "ps:"):
		id := strings.TrimPrefix(row.key, "ps:")
		a.ask("Delete this earlier pipeline's threads from the list? The tools still have their chats.", choice{'d', "Delete", func() {
			for _, e := range slices.Clone(a.sessions.entries) {
				if e.Pipeline == id {
					a.hideEntry(e)
				}
			}
		}}, choice{'n', "Cancel", func() {}})
	}
}

// Drawing.

// sidebarTabs draws the two tabs on the sidebar's first line, with their counts: the labels shorten
// to fit, and the Pipelines one is marked when an agent needs the user.
func (a *app) sidebarTabs(r rect) {
	s := &a.sessions
	threads, pipes := fmt.Sprint(a.threadCount()), fmt.Sprint(a.pipelineCount())
	needs := a.pipeNeedsUser()
	pi := either(needs, "●", "⛓")
	tiers := [][2]string{
		{"✻ Threads " + threads, pi + " Pipelines " + pipes},
		{"✻ Threads " + threads, pi + " Pipes " + pipes},
		{"✻ Threads " + threads, pi + " " + pipes},
		{"✻ " + threads, pi + " " + pipes},
	}
	labels := tiers[len(tiers)-1]
	for _, t := range tiers {
		if runewidth.StringWidth(t[0])+runewidth.StringWidth(t[1])+5 <= r.w-2 {
			labels = t
			break
		}
	}
	x := r.x + 1
	for i, label := range labels {
		style := a.th.muted
		switch {
		case i == s.tab:
			style = a.th.active.Bold(true)
		case i == tabPipelines && needs:
			style = a.pipeNeedsYou()
		case i == tabThreads:
			style = a.th.icon[viewColour[viewAI]]
		}
		text := " " + label + " "
		w := runewidth.StringWidth(text)
		a.put(x, r.y, r.x+r.w-1, text, style)
		a.hits = append(a.hits, hit{area: rect{x, r.y, w, 1}, click: func(int, int, tcell.ModMask) { a.setTab(i) }})
		x += w
		if i == 0 {
			x = a.put(x, r.y, r.x+r.w-1, "│", a.th.border)
		}
	}
}

// drawEmptySidebar says what an empty tab is for.
func (a *app) drawEmptySidebar(x, y, maxX int) {
	lines := []string{"No threads yet", "n starts one", "Del removes one"}
	if a.sessions.tab == tabPipelines {
		lines = []string{"No pipelines yet", "n starts one: a plan,", "agents, tests, a", "report. Del removes"}
	}
	for i, l := range lines {
		a.put(x, y+i, maxX, l, a.th.muted)
	}
}

// drawAgentHint draws, on the last line, what t does to the agent selected, which a click does too. It
// reports whether it drew.
func (a *app) drawAgentHint(x, y, maxX int, list []aiRow) bool {
	s := &a.sessions
	if s.sel < 0 || s.sel >= len(list) || y < 2 {
		return false
	}
	e := list[s.sel].e
	if e == nil || e.Pipeline == "" {
		return false
	}
	text := "t " + either(e.Shown, "Hide from Threads", "Show in Threads")
	a.put(x, y, maxX, runewidth.Truncate(text, maxX-x, "…"), a.th.accent)
	a.hits = append(a.hits, hit{area: rect{x - 1, y, maxX - x + 1, 1}, click: func(int, int, tcell.ModMask) { a.toggleShown(list[s.sel], true) }})
	return true
}

// drawPipeRow draws a row of the Pipelines tab that isn't a thread: the current pipeline, a step or
// an agent of it, or a paused pipeline.
func (a *app) drawPipeRow(row aiRow, x, y, maxX int, sel bool) {
	on := func(st tcell.Style) tcell.Style { return pick(sel, a.th.active, st) }
	if pp := row.paused; pp != nil {
		x = a.put(x, y, maxX, "⏸ ", on(a.pipeNeedsYou()))
		where := runewidth.Truncate(filepath.Base(pp.dir), 12, "…")
		if maxX-x < 30 {
			where = ""
		}
		end := maxX - runewidth.StringWidth(where) - 1
		a.put(end, y, maxX, where, on(a.th.muted))
		a.put(x, y, end-1, runewidth.Truncate(pp.title, max(0, end-1-x), "…"), on(a.th.primary))
		return
	}
	ref := row.pipe
	p := a.pipe
	fold := either(a.isFolded(row.key), "▸ ", "▾ ")
	switch {
	case ref.status:
		text, st := a.pipeStatus()
		a.put(x, y, maxX, runewidth.Truncate(text, maxX-x, "…"), on(st))
	case ref.step < 0:
		a.put(x, y, maxX, runewidth.Truncate(fold+"⛓ "+row.label, maxX-x, "…"), on(a.th.primary.Bold(true)))
	case ref.agent < 0:
		icon, word, st := a.stepState(ref.step)
		x = a.put(x, y, maxX, fold, on(a.th.muted))
		x = a.put(x, y, maxX, either(icon == "", "", icon+" "), on(st))
		end := maxX - runewidth.StringWidth(word) - 1
		a.put(end, y, maxX, word, on(st))
		a.put(x, y, end-1, runewidth.Truncate(row.label, max(0, end-1-x), "…"), on(a.th.primary))
	default:
		ag := p.stages[ref.step].agents[ref.agent]
		icon, word, st := a.agentState(ref.step, ref.agent)
		if p.state == pipeSetup {
			icon, word, st = "○", "", a.th.muted
		}
		x = a.put(x, y, maxX, icon+" ", on(st))
		end := maxX - runewidth.StringWidth(word) - 1
		a.put(end, y, maxX, word, on(st))
		x = a.put(x, y, end-1, runewidth.Truncate(row.label, max(0, end-1-x), "…"), on(a.th.primary))
		if end-x >= 12 { // The tool and model, if there's room.
			a.put(x, y, end-1, runewidth.Truncate("  "+ag.tool()+" · "+ag.modelName(), end-1-x, "…"), on(a.th.muted))
		}
	}
}
