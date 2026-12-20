package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"
)

func TestParallelThreads(t *testing.T) {
	gitEnv(t)
	u := withTool(t, "plain", map[string]string{"a.txt": "a\n"})
	u.git("init", "-q")
	u.git("add", ".")
	u.git("commit", "-q", "-m", "first")
	u.alt('a')
	u.press("w") // A thread in its own worktree, on a new branch.
	u.wait("Start in a new worktree")
	u.press("Claude Code")
	u.key(tcell.KeyEnter)
	u.wait("Branch for the worktree:")
	u.key(tcell.KeyEnter)
	u.wait("⎇ lazycode/claude-code-1")
	u.wait("tool args: --session-id") // In Claude Code's own screen.
	wt := filepath.Join(filepath.Dir(u.dir), filepath.Base(u.dir)+".worktrees", "lazycode-claude-code-1")
	if _, err := os.Stat(filepath.Join(wt, "a.txt")); err != nil {
		t.Fatal("no worktree:", err)
	}

	u.clickOn("◆") // The thread's terminal, in its folder: Alt+T goes to the tool in its screen.
	u.clickOn("Thread Terminal")
	u.wait("Terminal · ")
	u.sendLine("pwd")
	u.wait(filepath.Base(wt))
	u.alt('t')
	u.waitGone("Terminal · ")

	if err := os.WriteFile(filepath.Join(wt, "b.txt"), []byte("b\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	u.clickOn("◆")
	u.clickOn("Commit Thread…")
	u.wait("Commit everything changed in")
	u.sendLine("thread work")
	u.wait("Committed.")
	u.clickOn("◆")
	u.clickOn("Merge Thread Back")
	u.wait("Merge lazycode/claude-code-1 into")
	u.press("y")
	u.wait("Merged lazycode/claude-code-1")
	if _, err := os.Stat(filepath.Join(u.dir, "b.txt")); err != nil {
		t.Fatal("not merged back:", err)
	}
}

func TestChatShadesMessagesAndCode(t *testing.T) {
	a := &app{th: themeFor("dark")}
	c := &chat{items: []*chatItem{
		{kind: ciUser, text: "make it faster"},
		{kind: ciText, text: "Here:\n```go\nfunc f() {}\n```\nDone."},
	}}
	lines := a.chatLines(c, 60)
	var mine, code int
	for _, l := range lines {
		if strings.Contains(l.text, "```") {
			t.Errorf("a fence shows: %q", l.text)
		}
		switch l.fill {
		case a.th.mine:
			mine++
		case a.th.code:
			code++
		}
	}
	if mine != 3 { // A line of room, the message, a line of room.
		t.Errorf("%d lines on the user's shade", mine)
	}
	if code != 3 { // The language, the code, the bottom.
		t.Errorf("%d lines on code's shade", code)
	}
	if a.th.mine == a.th.bg || a.th.code == a.th.bg || a.th.mine == a.th.code {
		t.Error("the shades don't stand apart")
	}
}

func TestThreadHeaderButtons(t *testing.T) {
	u := withTool(t, "stay", nil)
	u.screen.SetSize(170, 45)
	u.startFake()
	u.wait("tool args:")

	u.clickOn("× Close") // Asleep, and off the screen, but still on the list.
	u.wait("Closed ")
	u.wait("No thread open. Pick one from the list")

	u.screen.SetSize(80, 25) // Narrow: the buttons shrink to their icons, and still work.
	u.post(tcell.NewEventResize(80, 25))
	u.until(func() bool { return !strings.Contains(u.lineWith("No thread open"), "New thread") }) // The header's; the list has its own.
	u.clickOn("✚  ")
	u.wait("Plain") // The tool picker.
}
