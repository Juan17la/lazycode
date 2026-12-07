package app

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Juan17la/lazycode/internal/session"
	"github.com/gdamore/tcell/v2"
)

// onUI runs f on the UI goroutine and waits for it.
func onUI(a *app, f func()) {
	done := make(chan bool)
	a.post(func() { f(); close(done) })
	<-done
}

// startNamed starts a new thread of the tool picked by name, and returns it.
func (u *ui) startNamed(a *app, name string) *sessionEntry {
	u.t.Helper()
	u.alt('a')
	u.press("n")
	u.wait("Start a session")
	u.press(name)
	u.key(tcell.KeyEnter)
	u.wait("tool args: ")
	var e *sessionEntry
	onUI(a, func() { e = a.sessions.cur })
	return e
}

func TestClaudeThreadOpensInItsScreen(t *testing.T) {
	u, a := withToolApp(t, "plain", nil)
	u.screen.SetSize(170, 45)
	u.post(tcell.NewEventResize(170, 45))
	e := u.startNamed(a, "Claude Code")
	u.wait("tool args: --session-id " + e.ID)
	onUI(a, func() {
		if a.native(e) || e.chat != nil || e.tab == nil {
			t.Error("a Claude Code thread should be a tab, not a chat")
		}
		a.closeThread()
	})
	// Closed before its first message, so Claude Code never saved it: --resume would fail.
	onUI(a, func() {
		h, _ := a.harness("Claude Code")
		if e.resumes(h) {
			t.Error("an unsaved chat can't resume")
		}
		a.openEntry(e)
	})
	u.wait("tool args: --session-id " + e.ID)
	// Saved by now: it resumes, and may sleep.
	saved := filepath.Join(os.Getenv("HOME"), ".claude", "projects", "x")
	if err := os.MkdirAll(saved, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(saved, e.ID+".jsonl"), []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	onUI(a, func() {
		h, _ := a.harness("Claude Code")
		if !e.resumes(h) {
			t.Error("a saved chat resumes")
		}
		a.closeThread()
		a.openEntry(e)
	})
	u.wait("tool args: --resume " + e.ID)
}

func TestPipelineAgentStaysAChat(t *testing.T) {
	a := &app{}
	for _, c := range []struct {
		e    sessionEntry
		want bool
	}{
		{sessionEntry{Session: session.Session{Harness: "Claude Code"}}, false},
		{sessionEntry{Session: session.Session{Harness: "Claude Code", Pipeline: "p"}}, true},
		{sessionEntry{Session: session.Session{Harness: "OpenCode", Headless: true}}, true},
		{sessionEntry{Session: session.Session{Harness: "OpenCode"}}, false},
	} {
		if got := a.native(&c.e); got != c.want {
			t.Errorf("%+v: native is %v", c.e.Session, got)
		}
	}
}

func TestOpenCodeLearnsItsID(t *testing.T) {
	was := listOpenCode
	t.Cleanup(func() { listOpenCode = was })
	listOpenCode = func(command, d string, env []string) ([]ocSession, error) {
		return []ocSession{
			{ID: "ses_old", Created: 1, Directory: d},
			{ID: "ses_mine", Created: time.Now().UnixMilli() + 1000, Directory: d},
		}, nil
	}
	u, a := withToolApp(t, "plain", nil)
	tool, _ := os.Executable()
	onUI(a, func() {
		a.cfg.Harness = append(a.cfg.Harness, session.Harness{Name: "OpenCode", Command: tool,
			StartArgs: []string{"--standalone"}, ResumeArgs: []string{"--standalone", "--session", "{tool_id}"}})
	})
	e := u.startNamed(a, "OpenCode")
	u.wait("tool args: --standalone") // Nothing made up: OpenCode makes its own session.
	u.until(func() bool {
		var id string
		onUI(a, func() { id = e.ToolID })
		return id == "ses_mine"
	})
	onUI(a, func() {
		a.closeThread()
		a.openEntry(e)
	})
	u.wait(fmt.Sprintf("tool args: --standalone --session %s", "ses_mine"))
}

func TestPickOpenCode(t *testing.T) {
	now := time.Now()
	mk := func(name string, ago time.Duration) *sessionEntry {
		e := &sessionEntry{Session: session.Session{ID: name, Harness: "OpenCode", Dir: "/work"}, tab: &tabItem{}}
		e.learnFrom = now.Add(-ago)
		return e
	}
	a1, a2 := mk("a", 2*time.Minute), mk("b", time.Minute)
	other := &sessionEntry{Session: session.Session{ID: "o", ToolID: "ses_taken", Harness: "OpenCode", Dir: "/work"}}
	past := &sessionEntry{Session: session.Session{ID: "pastone", Past: true, Harness: "OpenCode", Dir: "/work"}}
	a := &app{}
	a.sessions.entries = []*sessionEntry{a1, a2, other, past}
	ms := func(d time.Duration) int64 { return now.Add(d).UnixMilli() }
	list := []ocSession{
		{ID: "ses_before", Created: ms(-time.Hour), Directory: "/work"},
		{ID: "ses_taken", Created: ms(-90 * time.Second), Directory: "/work"},
		{ID: "ses_pastone", Created: ms(-80 * time.Second), Directory: "/work"},
		{ID: "ses_elsewhere", Created: ms(-80 * time.Second), Directory: "/other"},
		{ID: "ses_one", Created: ms(-70 * time.Second), Directory: "/work"},
		{ID: "ses_two", Created: ms(-30 * time.Second), Directory: "/work"},
	}
	// The earlier thread has the first claim, and takes the earliest it can.
	if got := a.pickOpenCode(a2, list); got != "" {
		t.Errorf("the later thread must wait, got %q", got)
	}
	if got := a.pickOpenCode(a1, list); got != "ses_one" {
		t.Errorf("earliest thread: %q", got)
	}
	a1.ToolID = "ses_one"
	if got := a.pickOpenCode(a2, list); got != "ses_two" {
		t.Errorf("then the later: %q", got)
	}
	if got := a.pickOpenCode(a2, list[:1]); got != "" {
		t.Errorf("nothing fits yet: %q", got)
	}
}

func TestOpenCodeResumes(t *testing.T) {
	h := session.Defaults()[1]
	mk := func(s session.Session) *sessionEntry { s.Harness = "OpenCode"; return &sessionEntry{Session: s} }
	if mk(session.Session{ID: "made-up"}).resumes(h) {
		t.Error("an old thread with an ID made up here starts afresh")
	}
	if !mk(session.Session{ID: "x", ToolID: "ses_a"}).resumes(h) {
		t.Error("a learned ID resumes")
	}
	past := mk(session.Session{ID: "df51", Past: true})
	if !past.resumes(h) || past.toolID(h) != "ses_df51" {
		t.Errorf("History's ID is OpenCode's without ses_: %q", past.toolID(h))
	}
	// A thread's own session isn't listed again in History, whichever way it's spelled.
	a := &app{}
	a.sessions.entries = []*sessionEntry{mk(session.Session{ID: "x", ToolID: "ses_df51"})}
	a.sessions.history = []session.Past{{Harness: "OpenCode", ID: "df51", Title: "t"}, {Harness: "OpenCode", ID: "zz", Title: "u"}}
	if rows := a.pastRows(); len(rows) != 1 || rows[0].past.ID != "zz" {
		t.Errorf("%+v", rows)
	}
}
