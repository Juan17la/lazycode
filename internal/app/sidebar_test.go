package app

import (
	"strings"
	"testing"
	"time"

	"github.com/Juan17la/lazycode/internal/project"
	"github.com/Juan17la/lazycode/internal/session"
	"github.com/gdamore/tcell/v2"
)

// sidebarApp is an app in Orchestrator with a pipeline whose agents have threads, and one plain thread.
func sidebarApp(t *testing.T) *app {
	t.Helper()
	screen := tcell.NewSimulationScreen("UTF-8")
	if err := screen.Init(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(screen.Fini)
	screen.SetSize(100, 30)
	dir := workDir(t, map[string]string{"a.txt": "x\n"})
	t.Setenv("WAYLAND_DISPLAY", "")
	t.Setenv("DISPLAY", "")
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Setenv("LocalAppData", t.TempDir())
	a := newApp(screen, []project.Project{{Name: "p", Dirs: []string{dir}}}, dir, "")
	a.sessions.path, _ = session.StatePath()
	a.sessions.send = func(string, string) {}
	t.Cleanup(func() { close(a.done) })
	a.enterOrchestrator()
	return a
}

func (a *app) addThread(name, pipeline string) *sessionEntry {
	e := &sessionEntry{}
	e.ID, e.Name, e.Harness, e.Dir, e.Created = name, name, "Claude Code", a.dirPath(), time.Now()
	e.Pipeline = pipeline
	if pipeline != "" {
		e.PipeTitle = "count calls"
	}
	a.sessions.entries = append(a.sessions.entries, e)
	return e
}

func (a *app) screenText() string {
	a.draw()
	cells, w, h := a.screen.(tcell.SimulationScreen).GetContents()
	var b strings.Builder
	for y := range h {
		for x := range w {
			b.WriteString(string(cells[y*w+x].Runes))
		}
		b.WriteByte('\n')
	}
	return b.String()
}

func labels(rows []aiRow) []string {
	var out []string
	for _, r := range rows {
		out = append(out, r.label)
	}
	return out
}

func hasLabel(rows []aiRow, label string) bool {
	for _, r := range rows {
		if r.label == label {
			return true
		}
	}
	return false
}

func TestPipelineAgentsStayOutOfThreads(t *testing.T) {
	a := sidebarApp(t)
	a.addThread("plain", "")
	a.pipe = a.freshPipeline()
	ag := a.addThread("Pipeline Plan", a.pipe.id)
	a.pipe.stages[0].agents[0].e = ag
	a.pipe.state, a.pipe.busy[ag] = pipeRunning, true // Working now.

	if hasLabel(a.threadRowsAll(), ag.Name) || !hasLabel(a.threadRowsAll(), "plain") {
		t.Fatalf("threads: %v", labels(a.threadRowsAll()))
	}
	if a.threadCount() != 1 {
		t.Fatalf("threads counted: %d", a.threadCount())
	}
	// Once it's over, and its pipeline is an earlier one, it's still not a thread.
	a.pipe = nil
	if hasLabel(a.threadRowsAll(), ag.Name) {
		t.Fatal("an earlier agent is in Threads")
	}
	// Asking for it puts it there, and it's still in the pipelines.
	a.sessions.tab = tabPipelines
	a.fold("ps:"+ag.Pipeline, false) // Earlier runs are folded until opened.
	rows := a.aiRows()
	i := -1
	for j, r := range rows {
		if r.e == ag {
			i = j
		}
	}
	if i < 0 {
		t.Fatalf("pipelines: %v", labels(rows))
	}
	a.sessions.sel = i
	a.sessions.tab = tabPipelines
	a.do("session.show")
	if !ag.Shown || !hasLabel(a.threadRowsAll(), ag.Name) || a.threadCount() != 2 {
		t.Fatalf("shown: %v %v", ag.Shown, labels(a.threadRowsAll()))
	}
	if !hasLabel(a.pipelineRows(), ag.Name) {
		t.Fatal("a shown agent left the pipelines")
	}
	a.do("session.show")
	if ag.Shown || hasLabel(a.threadRowsAll(), ag.Name) {
		t.Fatal("not hidden again")
	}
	if !a.pastRowsKnow(ag) {
		t.Fatal("a hidden agent's session would show in History")
	}
}

// pastRowsKnow reports whether History leaves out a session of the entry.
func (a *app) pastRowsKnow(e *sessionEntry) bool {
	a.sessions.history = []session.Past{{ID: e.ID, Harness: e.Harness, Title: "x", Updated: time.Now()}}
	return len(a.pastRows()) == 0
}

func TestAgentsOfEarlierPipelinesMigrateAndGroup(t *testing.T) {
	a := sidebarApp(t)
	old := session.Session{ID: "o1", Name: "Pipeline Plan", Harness: "Claude Code", Dir: a.dirPath(), Approve: permCustom, Created: time.Now().Add(-48 * time.Hour)}
	plain := session.Session{ID: "p1", Name: "Pipeline notes", Harness: "Claude Code", Dir: a.dirPath(), Created: time.Now()}
	tagged := session.Session{ID: "t1", Name: "Pipeline Test", Harness: "Claude Code", Dir: a.dirPath(), Approve: permCustom, Pipeline: "r2", PipeTitle: "second run", Created: time.Now()}
	if err := session.Save(a.sessions.path, []session.Session{old, plain, tagged}); err != nil {
		t.Fatal(err)
	}
	a.loadSessions()
	byID := map[string]*sessionEntry{}
	for _, e := range a.sessions.entries {
		byID[e.ID] = e
	}
	if byID["o1"].Pipeline != "old" || byID["o1"].PipeTitle != "Earlier pipelines" || byID["p1"].Pipeline != "" || byID["t1"].Pipeline != "r2" {
		t.Fatalf("migrated: %+v %+v %+v", byID["o1"].Session, byID["p1"].Session, byID["t1"].Session)
	}
	a.sessions.tab = tabPipelines
	rows := a.pipelineRows()
	if !hasLabel(rows, "Earlier pipelines (2)") || len(rows) != 3 { // Folded: the heading and the two runs.
		t.Fatalf("groups folded: %v", labels(rows))
	}
	if rows[1].key != "ps:r2" { // Newest first.
		t.Fatalf("order: %v", labels(rows))
	}
	a.fold("ps:r2", false)
	rows = a.pipelineRows()
	if len(rows) != 4 || rows[2].e != byID["t1"] {
		t.Fatalf("one open: %v", labels(rows))
	}
	if a.pipelineCount() != 2 {
		t.Fatalf("counted %d", a.pipelineCount())
	}
	// Deleting a whole earlier pipeline takes its agents off the list.
	a.sessions.sel = 1
	a.do("session.hide")
	a.handleKey(tcell.NewEventKey(tcell.KeyRune, 'd', 0)) // The question is asked first.
	if a.pipeGroups() != nil && len(a.pipeGroups()) != 1 || a.sessions.has(byID["t1"]) || !a.sessions.has(byID["o1"]) {
		t.Fatalf("left: %v", labels(a.pipelineRows()))
	}
}

func TestCurrentPipelineRowsFollowItsState(t *testing.T) {
	a := sidebarApp(t)
	a.pipe = a.freshPipeline()
	p := a.pipe
	p.stages[0].rules = "count calls"
	a.sessions.tab = tabPipelines
	rows := a.pipelineRows()
	if rows[0].label != "count calls" || rows[0].pipe == nil {
		t.Fatalf("rows: %v", labels(rows))
	}
	agents := 0
	for _, r := range rows {
		if r.pipe != nil && r.pipe.agent >= 0 {
			agents++
		}
	}
	if agents != 5 {
		t.Fatalf("%d agent rows", agents)
	}
	ag := a.addThread("Pipeline Implement", p.id)
	p.stages[1].agents[0].e = ag
	p.state, p.run, p.busy[ag] = pipeRunning, 1, true
	ag.chat = &chat{busy: true}
	if _, word, _ := a.agentState(1, 0); word != "working" {
		t.Fatalf("agent is %q", word)
	}
	text := a.screenText()
	for _, want := range []string{"Implement", "working", "Plan"} {
		if !strings.Contains(text, want) {
			t.Errorf("%q isn't in the sidebar:\n%s", want, text)
		}
	}
	// Folding a step hides its agents.
	a.fold("pt:1", true)
	for _, r := range a.pipelineRows() {
		if r.pipe != nil && r.pipe.step == 1 && r.pipe.agent >= 0 {
			t.Fatal("a folded step shows its agents")
		}
	}
	// Enter on an agent selects its box in the flow.
	a.fold("pt:1", false)
	for i, r := range a.pipelineRows() {
		if r.pipe != nil && r.pipe.step == 1 && r.pipe.agent == 0 {
			a.sessions.sel = i
		}
	}
	a.sessions.cur, a.tabFocused = nil, false
	p.sel = 0
	a.do("tree.select")
	if p.sel != 1 || !a.pipeOn() {
		t.Fatalf("flow at %d, on %v", p.sel, a.pipeOn())
	}
	// A running agent isn't deleted from the sidebar.
	a.tabFocused = false
	a.do("session.hide")
	if !a.sessions.has(ag) {
		t.Fatal("deleted an agent of the running pipeline")
	}
}

func (s *sessionList) has(e *sessionEntry) bool {
	for _, o := range s.entries {
		if o == e {
			return true
		}
	}
	return false
}

func TestSidebarTabsSwitchByKeyAndClick(t *testing.T) {
	a := sidebarApp(t)
	a.addThread("plain", "")
	a.do("view.sessions")
	if a.sessions.tab != tabThreads {
		t.Fatal("not on Threads")
	}
	text := a.screenText()
	if !strings.Contains(text, "Threads 1") || !strings.Contains(text, "Pipelines 0") {
		t.Fatalf("tabs:\n%s", text)
	}
	a.handleKey(tcell.NewEventKey(tcell.KeyRune, ']', 0))
	if a.sessions.tab != tabPipelines || !strings.Contains(a.screenText(), "No pipelines yet") {
		t.Fatalf("] didn't show Pipelines: %d", a.sessions.tab)
	}
	a.handleKey(tcell.NewEventKey(tcell.KeyRune, '[', 0))
	if a.sessions.tab != tabThreads {
		t.Fatal("[ didn't go back")
	}
	// A click on the tab.
	a.screenText()
	var x, y int
	for row, line := range strings.Split(a.screenText(), "\n") {
		if i := strings.Index(line, "Pipelines"); i >= 0 {
			x, y = len([]rune(line[:i])), row
			break
		}
	}
	a.handle(tcell.NewEventMouse(x, y, tcell.Button1, 0))
	a.handle(tcell.NewEventMouse(x, y, tcell.ButtonNone, 0))
	if a.sessions.tab != tabPipelines {
		t.Fatalf("a click didn't show Pipelines (at %d,%d)", x, y)
	}
	// Showing the pipeline selects its tab, and a thread selects Threads.
	a.setTab(tabThreads)
	a.showPipeline()
	if a.sessions.tab != tabPipelines {
		t.Fatal("showPipeline kept Threads")
	}
	e := a.sessions.entries[0]
	a.openEntry(e)
	if a.sessions.tab != tabThreads {
		t.Fatal("a thread didn't select Threads")
	}
}

func TestPipelinesTabMarksAnAgentThatNeedsYou(t *testing.T) {
	a := sidebarApp(t)
	a.pipe = a.freshPipeline()
	if a.pipeNeedsUser() {
		t.Fatal("needs the user from the start")
	}
	a.pipe.state = pipeDeciding
	if !a.pipeNeedsUser() || !strings.Contains(a.screenText(), "● Pipelines") {
		t.Fatalf("not marked:\n%s", a.screenText())
	}
	a.screen.SetSize(24, 30) // A narrow sidebar still shows both tabs.
	a.screenText()
}
