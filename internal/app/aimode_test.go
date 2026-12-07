package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Juan17la/lazycode/internal/project"
	"github.com/Juan17la/lazycode/internal/session"
	"github.com/gdamore/tcell/v2"
)

func TestAIModeTogglesAndComesBack(t *testing.T) {
	u := withTool(t, "stay", map[string]string{"a.txt": "x"})
	u.startFake() // A new thread opens in Orchestrator, in the tool.
	u.wait("Threads")
	u.sendLine("hello")
	u.wait("got: hello")

	u.alt('a') // Out to Code, which shows no AI.
	u.wait("Editor")
	u.waitGone("Threads")
	u.waitGone("Fake 1")

	u.alt('a') // And back, into the same tool, ready to type.
	u.wait("Threads")
	u.sendLine("again")
	u.wait("got: again")

	u.key(tcell.KeyCtrlBackslash) // Out to the tree, and Ctrl+Space back in.
	u.key(tcell.KeyCtrlSpace)
	u.sendLine("again")
	u.wait("got: again")
}

func TestAIModeWithNoSessions(t *testing.T) {
	u := withTool(t, "stay", nil)
	u.alt('a')
	u.wait("No threads yet. ✚ New thread starts one")
	u.press("n")
	u.wait("Start a session")
	u.press("Fake")
	u.key(tcell.KeyEnter)
	u.wait("tool args: --session-id")
	u.wait("Threads") // Still in AI mode, showing the new one.
}

func TestAITreeGroupsByProjectAndFolder(t *testing.T) {
	a, first, _ := sessionApp(t)
	dir := a.projects[0].Dirs[0]
	a.projects = append(a.projects, project.Project{Name: "web", Dirs: []string{"/w/front", "/w/api"}})
	add := func(name, dir string, age time.Duration) *sessionEntry {
		e := &sessionEntry{Session: session.Session{Name: name, Dir: dir, Created: time.Now().Add(-age)}}
		a.sessions.entries = append(a.sessions.entries, e)
		return e
	}
	first.Created = time.Now().Add(-time.Hour)
	add("newer", dir, time.Minute)
	add("front", "/w/front/src", time.Minute)
	add("api", "/w/api", time.Minute)
	add("lost", "/elsewhere", time.Minute)
	add("gone", "/elsewhere", 0).Hidden = true

	var got []string
	for _, r := range a.aiRows() {
		got = append(got, strings.Repeat(" ", r.depth)+r.label)
	}
	want := []string{"p", " newer", " Fake 1", "web", " front", "  front", " api", "  api", "Other folders", " lost"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("tree:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	a.fold("p:web", true)
	if rows := a.aiRows(); len(rows) != 6 {
		t.Fatalf("folding web should leave 6 rows, got %d", len(rows))
	}
	a.selectEntry(a.sessions.entries[2]) // front, folded away: it unfolds.
	if row, _ := a.selected(a.aiRows()); row.label != "front" || row.e == nil {
		t.Fatalf("selected %+v", row)
	}
}

func TestHistoryReadsThenResumes(t *testing.T) {
	file := filepath.Join(t.TempDir(), "past-1.jsonl")
	os.WriteFile(file, []byte(`{"type":"user","message":{"role":"user","content":"Fix the login"}}
{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"The cookie was late."}]}}
`), 0o644) //nolint:errcheck // Read back below.
	old := readHistory
	t.Cleanup(func() { readHistory = old })
	readHistory = func(dirs []string) []session.Past {
		return []session.Past{{Harness: "Fake", ID: "past-1", Title: "Fix the login", Dir: dirs[0], Path: file, Updated: time.Now()}}
	}
	u := withTool(t, "stay", nil)
	u.alt('a')
	u.wait("History (1)")
	u.key(tcell.KeyEnter) // Unfold it.
	u.wait("Today  1")    // Grouped by when.
	u.wait("Fix the login")
	u.key(tcell.KeyDown)
	u.key(tcell.KeyDown)
	u.key(tcell.KeyEnter) // Read it.
	u.wait("The cookie was late.")
	u.wait("Enter in the sidebar resumes it")
	u.key(tcell.KeyEnter) // Resume it, as a thread of its own.
	u.wait("tool args: --resume past-1")
	u.waitGone("History (1)")

	u.key(tcell.KeyCtrlBackslash) // Archived: off the list, and not back in History.
	u.key(tcell.KeyDelete)
	u.wait("is deleted from the list")
	u.waitGone("Today  1")
	u.waitGone("History (1)")
}

func TestPinnedThreadsComeFirst(t *testing.T) {
	a, first, _ := sessionApp(t)
	first.Created = time.Now().Add(-time.Hour)
	newer := &sessionEntry{Session: session.Session{Name: "newer", Dir: first.Dir, Created: time.Now()}}
	a.sessions.entries = append(a.sessions.entries, newer)
	a.pinRow(aiRow{e: first})
	if rows := a.aiRows(); rows[1].e != first || rows[2].e != newer {
		t.Fatalf("pinned isn't first: %+v", rows)
	}
}

func TestAIModeComesBackToThePipeline(t *testing.T) {
	u := withTool(t, "stay", map[string]string{"a.txt": "x"})
	u.startFake()
	u.wait("Threads")
	u.clickOn("⛓ Pipes")
	u.clickOn("✚ Pipeline") // Shown in place of the thread.
	u.wait("⛓ New pipeline")
	u.alt('a')
	u.wait("Editor")
	u.alt('a') // Back to the pipeline, not the thread used last.
	u.wait("⛓ New pipeline")
	u.waitGone("tool args:")
}

func TestAIModeComesBackToTheThreadAfterATerminal(t *testing.T) {
	u := withTool(t, "stay", nil)
	u.startFake()
	u.sendLine("hello")
	u.wait("got: hello")
	u.alt('a')
	u.wait("Editor")
	tool, _ := os.Executable()
	name := strings.TrimSuffix(filepath.Base(tool), filepath.Ext(tool))
	u.run("term " + tool) // A terminal in Code makes a shell the shown one, in AI mode.
	u.wait("❯ " + name)
	u.alt('a')
	u.wait("got: hello") // The thread that was left.
}

func TestAIModeFirstTimeShowsTheLastThread(t *testing.T) {
	u := withTool(t, "stay", nil)
	u.startFake()
	u.key(tcell.KeyCtrlBackslash)
	time.Sleep(quietPeriod + 100*time.Millisecond) // So that it doesn't look busy.
	u.run("q")
	u.quit()

	later := launch(t, u.dir)
	later.alt('a') // Nothing was shown in this run yet, so the thread used last, asleep.
	later.wait("Fake 1 is asleep")
}
