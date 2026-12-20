package app

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Juan17la/lazycode/internal/bots"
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
	u.wait("Choose a bot")
	u.wait("10 teammates")
	u.wait("Threads") // Beside the threads, in Orchestrator.
	u.key(tcell.KeyEnd)
	u.wait("✚ Make your own")
	u.key(tcell.KeyHome)
	u.key(tcell.KeyEnter) // A bot opens as a chat, ready for a task.
	u.wait("Task for Architect")
	u.wait("How I work")
	u.wait("Try one of these")
	u.wait("Rules I keep")
	u.key(tcell.KeyEsc) // Back to the bots, then out.
	u.wait("Choose a bot")
	u.clickOn("Builder") // One click opens it.
	u.wait("Task for Builder")
	u.clickOn("‹ All bots")
	u.wait("Choose a bot")
	u.key(tcell.KeyEsc)
	u.waitGone("Choose a bot")
	u.wait("No threads yet")
}

// A bot starts from its chat: a suggestion fills the task, the chips change this run, Enter starts it as
// a thread of its tool, on its own branch, with the bot's flags and the whole prompt.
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
	argsFile := filepath.Join(t.TempDir(), "args")
	t.Setenv("LAZYCODE_TEST_ARGS_FILE", argsFile)
	u.screen.SetSize(160, 50)
	u.alt('b')
	u.wait("Choose a bot")
	u.press("lll") // QA engineer.
	u.key(tcell.KeyEnter)
	u.wait("Task for QA engineer")
	u.key(tcell.KeyEnter) // Nothing typed and nothing picked: it says so.
	u.wait("Give the bot a task first.")
	u.clickOn("▸ Write tests for …")
	u.wait("│ Write tests for ")
	u.press("the parser")
	u.mod(tcell.KeyCtrlE, tcell.ModCtrl) // edit, then ask, then plan.
	u.wait("ask: asks before each change")
	u.mod(tcell.KeyCtrlE, tcell.ModCtrl)
	u.wait("plan: reads, changes nothing")
	u.key(tcell.KeyEnter)
	u.wait("cwd: bots-write-tests-for-the-parser") // The tool runs in the worktree, with the prompt last.
	u.wait("# The task")
	data, err := os.ReadFile(argsFile)
	args := strings.Split(string(data), "\n")
	if err != nil || !slices.Contains(args, "--permission-mode") || args[slices.Index(args, "--permission-mode")+1] != "plan" {
		t.Fatalf("the mode chosen in the chat isn't passed: %q, %v", args, err)
	}
	if last := args[len(args)-1]; !strings.HasSuffix(strings.TrimSpace(strings.Join(args[slices.Index(args, "--"):], "\n")), "Write tests for the parser") {
		t.Errorf("the prompt isn't last: %q", last)
	}
	u.wait("QA: Write tests for the parser")
	wt := filepath.Join(filepath.Dir(u.dir), filepath.Base(u.dir)+".worktrees", "bots-write-tests-for-the-parser")
	if _, err := os.Stat(filepath.Join(wt, "a.txt")); err != nil {
		t.Fatalf("no worktree: %v", err)
	}
	// The same task again gets its own branch rather than failing on the first one's.
	if got := freeBranch(context.Background(), u.dir, "bots/write-tests-for-the-parser"); got != "bots/write-tests-for-the-parser-2" {
		t.Errorf("second branch %q", got)
	}
}

// Making a bot in steps: start from QA, rename it, drop its method, add two rules, change how it runs,
// look it over, make it. The file it writes loads, and its chat opens.
func TestMakeYourOwnBot(t *testing.T) {
	u := start(t, map[string]string{"a.txt": "x\n"})
	u.screen.SetSize(120, 40)
	u.alt('b')
	u.wait("Choose a bot")
	u.key(tcell.KeyEnd)
	u.key(tcell.KeyEnter)
	u.wait("Start from")
	u.key(tcell.KeyDown)
	u.key(tcell.KeyDown)
	u.key(tcell.KeyDown) // QA engineer.
	u.key(tcell.KeyEnter)
	u.wait("▏My QA engineer")
	u.wait("▏MQ")
	for range len("My QA engineer") {
		u.key(tcell.KeyBackspace2)
	}
	u.key(tcell.KeyEnter) // No name: it stays.
	u.wait("Give the bot a name")
	u.press("Payments QA")
	u.wait("▏PQ") // The badge follows the name.
	u.key(tcell.KeyEnter)
	u.wait("From QA engineer")
	u.key(tcell.KeyDown) // How you work.
	u.press(" ")
	u.wait("☐ How you work")
	u.key(tcell.KeyDown)
	u.key(tcell.KeyDown) // The new rule's field.
	u.press("Use pnpm, never npm.")
	u.key(tcell.KeyEnter)
	u.wait("• Use pnpm, never npm.")
	u.press("Never call the real Stripe API.")
	u.key(tcell.KeyEnter)
	u.wait("• Never call the real Stripe API.")
	u.key(tcell.KeyEnter) // An empty field goes on.
	u.wait("How it runs")
	u.key(tcell.KeyDown) // Mode: edit, then ask.
	u.key(tcell.KeyRight)
	u.wait("ask: asks before each change")
	u.key(tcell.KeyDown)
	u.press(" ")        // Own branch off.
	u.key(tcell.KeyEsc) // A step back keeps what was chosen.
	u.wait("• Use pnpm, never npm.")
	u.clickOn("Next ›")
	u.wait("ask: asks before each change")
	u.clickOn("Next ›")
	u.wait("What it's told")
	u.wait("keeps 2 of 3 parts · 2 rules of your") // The line wraps after this.
	u.key(tcell.KeyEnter)                          // Make it.
	u.wait("Task for Payments QA")
	u.wait("Payments QA is made")

	set := bots.Load(filepath.Join(u.dir, ".lazycode", "bots"))
	b := set.Find("payments-qa")
	if len(set.Errs) > 0 || b == nil {
		t.Fatalf("didn't load: %v", set.Errs)
	}
	if b.Name != "Payments QA" || b.Badge != "PQ" || b.Mode != "ask" || b.Worktree || len(b.Starters) == 0 {
		t.Errorf("settings: %+v", b)
	}
	for _, want := range []string{"# Your role: Payments QA", "You find out whether", "## Rules", "## Also\n\n- Use pnpm, never npm.\n- Never call the real Stripe API."} {
		if !strings.Contains(b.Prompt, want) {
			t.Errorf("prompt lacks %q:\n%s", want, b.Prompt)
		}
	}
	if strings.Contains(b.Prompt, "How you work") {
		t.Errorf("the method was dropped, but it's there:\n%s", b.Prompt)
	}

	// It's one of the bots now; making it again asks before replacing it.
	u.key(tcell.KeyEsc)
	u.wait("11 teammates")
	u.press("n")
	u.wait("Start from")
	u.key(tcell.KeyUp) // Round to the last: Blank.
	u.key(tcell.KeyEnter)
	u.press("Payments QA")
	u.key(tcell.KeyEnter)
	u.wait("A blank bot starts")
	u.key(tcell.KeyEnter)
	u.key(tcell.KeyEnter)
	u.key(tcell.KeyDown)
	u.key(tcell.KeyDown)
	u.key(tcell.KeyDown)
	u.key(tcell.KeyDown)
	u.key(tcell.KeyEnter)
	u.wait("What it's told")
	u.wait("This replaces Payments QA")
	u.key(tcell.KeyEnter)
	u.wait("payments-qa.md is here already. Replace it?")
	u.press("c")
	u.waitGone("Replace it?")
	again := bots.Load(filepath.Join(u.dir, ".lazycode", "bots"))
	if b := again.Find("payments-qa"); b == nil || b.Mode != "ask" {
		t.Fatal("replaced after Cancel")
	}
}

// The bots sit beside the threads: clicking a thread goes back to it.
func TestBotsBesideTheThreads(t *testing.T) {
	u := withTool(t, "stay", nil)
	u.screen.SetSize(120, 40)
	u.startFake()
	u.key(tcell.KeyCtrlBackslash) // Out of the tool, whose keys Alt+B would be.
	u.alt('b')
	u.wait("Choose a bot")
	u.wait("Fake") // The thread, still listed.
	u.clickInList("Fake")
	u.waitGone("Choose a bot")
	u.wait("tool args: --session-id")
}

// At 80x24 every bot screen keeps what it needs: the cards, the task box and Start, and the steps.
func TestBotScreensAt80x24(t *testing.T) {
	u := start(t, map[string]string{"a.txt": "x\n"})
	u.screen.SetSize(80, 24)
	u.post(tcell.NewEventResize(80, 24))
	u.alt('b')
	u.wait("Choose a bot")
	u.wait("Architect")
	u.key(tcell.KeyEnter)
	u.wait("Task for Architect")
	u.wait("▶ Start")
	u.wait("Try one of these") // Kept over the method, which goes first when it's short of room.
	u.key(tcell.KeyEsc)
	u.press("n")
	u.wait("Start from")
	u.wait("Architect")
	for _, line := range strings.Split(u.text(), "\n") {
		if n := len([]rune(line)); n > 80 {
			t.Fatalf("%d wide: %q", n, line)
		}
	}
}
