package app

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"
)

func TestBotBranch(t *testing.T) {
	for task, want := range map[string]string{
		"Test the retry logic in client.go!": "bots/test-the-retry-logic-in-client-go",
		"   ":                                "bots/task",
		strings.Repeat("word ", 20):          "bots/word-word-word-word-word-word-word-word",
		strings.Repeat("a", 60) + " b":       "bots/" + strings.Repeat("a", 40),
		"¿Añadir botón?":                     "bots/a-adir-bot-n",
		"--force; rm -rf /":                  "bots/force-rm-rf",
	} {
		if got := botBranch(task); got != want {
			t.Errorf("%q: %q, want %q", task, got, want)
		}
	}
}

func TestBotsGallery(t *testing.T) {
	u := start(t, map[string]string{"a.txt": "x\n"})
	u.screen.SetSize(120, 40)
	u.run("bots")
	u.wait("10 teammates")
	for _, name := range []string{"Architect", "QA engineer", "DevOps engineer"} {
		if !strings.Contains(u.text(), name) {
			u.wait(name) // Off the screen rows are fine only if the page scrolls to them.
		}
	}
	u.key(tcell.KeyEnd)
	u.wait("DevOps engineer")
	u.key(tcell.KeyHome)
	u.key(tcell.KeyEnter)
	u.wait("Start Architect")
	u.wait("Plan how to add")
	u.key(tcell.KeyEsc)
	u.waitGone("Start Architect")

	// n writes a new bot into the folder and opens it.
	u.press("n")
	u.wait("Name of the new bot")
	u.press("Mobile dev")
	u.key(tcell.KeyEnter)
	u.wait("# Your role: Mobile dev") // Open in Code.
	if data, err := os.ReadFile(filepath.Join(u.dir, ".lazycode", "bots", "mobile-dev.md")); err != nil || !strings.Contains(string(data), `name = "Mobile dev"`) {
		t.Fatalf("new bot file: %q, %v", data, err)
	}
	u.alt('b') // The editor has the keys now, so : would be typed.
	u.wait("11 teammates")
}

// A bot starts as a thread of its tool, on its own branch, with the bot's flags and the whole prompt.
func TestStartBot(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	u, _ := withToolApp(t, "stay", map[string]string{"a.txt": "x\n"})
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"add", "."}, {"-c", "user.name=t", "-c", "user.email=t@t", "commit", "-qm", "one"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = u.dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s", args, out)
		}
	}
	u.screen.SetSize(160, 50)
	u.run("bots")
	u.wait("10 teammates")
	u.press("lll") // QA engineer.
	u.key(tcell.KeyEnter)
	u.wait("Start QA engineer")
	u.press("Test the parser")
	u.key(tcell.KeyEnter)
	u.wait("cwd: bots-test-the-parser") // The tool runs in the worktree, with the prompt last.
	u.wait("# The task")
	u.wait("QA: Test the parser")
	wt := filepath.Join(filepath.Dir(u.dir), filepath.Base(u.dir)+".worktrees", "bots-test-the-parser")
	if _, err := os.Stat(filepath.Join(wt, "a.txt")); err != nil {
		t.Fatalf("no worktree: %v", err)
	}
	// The same task again gets its own branch rather than failing on the first one's.
	if got := freeBranch(context.Background(), u.dir, "bots/test-the-parser"); got != "bots/test-the-parser-2" {
		t.Errorf("second branch %q", got)
	}
}
