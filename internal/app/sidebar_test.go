package app

import (
	"strings"
	"testing"
	"time"

	"github.com/Juan17la/lazycode/internal/project"
	"github.com/Juan17la/lazycode/internal/session"
	"github.com/gdamore/tcell/v2"
)

// sidebarApp is an app in Orchestrator, with no threads yet.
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

func (a *app) addThread(name string) *sessionEntry {
	e := &sessionEntry{}
	e.ID, e.Name, e.Harness, e.Dir, e.Created = name, name, "Claude Code", a.dirPath(), time.Now()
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

func (s *sessionList) has(e *sessionEntry) bool {
	for _, o := range s.entries {
		if o == e {
			return true
		}
	}
	return false
}

func TestOldPipelineAgentsLeaveTheList(t *testing.T) {
	a := sidebarApp(t)
	old := session.Session{ID: "o1", Name: "Pipeline Plan", Harness: "Claude Code", Dir: a.dirPath(), Headless: true}
	plain := session.Session{ID: "p1", Name: "Pipeline notes", Harness: "Claude Code", Dir: a.dirPath()}
	tagged := session.Session{ID: "t1", Name: "Test", Harness: "Claude Code", Dir: a.dirPath(), Pipeline: "r2"}
	if err := session.Save(a.sessions.path, []session.Session{old, plain, tagged}); err != nil {
		t.Fatal(err)
	}
	a.loadSessions()
	if len(a.sessions.entries) != 1 || a.sessions.entries[0].ID != "p1" {
		t.Fatalf("kept: %v", labels(a.aiRows()))
	}
	if text := a.screenText(); !strings.Contains(text, "Threads 1") || strings.Contains(text, "Pipeline") && !strings.Contains(text, "Pipeline notes") {
		t.Fatalf("sidebar:\n%s", text)
	}
}
